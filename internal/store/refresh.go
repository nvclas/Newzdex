package store

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
	"newzdex/internal/media"
	"newzdex/internal/parse"
)

// known is everything stored about a release on which its rating is based.
type known struct {
	id                                int64
	prefix, resolved, contents, probe string
	nfo                               string
	filesTotal, expected, minutes     int
	files                             fileSummary

	name      string
	readable  bool
	described parse.Attributes
	title     *Title // from the film database
	asked     bool   // whether that has been searched
}

// refresh derives name, completeness, attributes and rating from everything stored
// about releases: files, archive contents, NFO, film database.
func refresh(tx conn, ids []int64) error {
	releases := map[int64]*known{}
	if err := tx.each(func(scan func(...any) error) error {
		k, t := &known{}, Title{}
		found := false
		err := scan(&k.id, &k.prefix, &k.filesTotal, &k.expected, &k.resolved, &k.contents, &k.probe, &k.nfo, &k.minutes, &k.asked, &found, &t.Series, &t.Name, &t.Original)
		if releases[k.id] = k; found {
			k.title = &t
		}
		return err
	}, "SELECT r.id, r.prefix, r.files_total, r.expected, r.resolved, r.contents, r.media, coalesce(n.text, ''), coalesce(t.minutes, 0),"+
		" k.key IS NOT NULL, t.id IS NOT NULL, coalesce(t.series, FALSE), coalesce(t.name, ''), coalesce(t.original, '')"+
		" FROM releases r LEFT JOIN nfos n ON n.release_id = r.id LEFT JOIN title_keys k ON k.key = r.title_key AND r.title_key <> ''"+
		" LEFT JOIN titles t ON t.id = k.title_id WHERE r.id = ANY(?)", pq.Array(ids)); err != nil {
		return err
	}
	if err := tx.each(func(scan func(...any) error) error {
		var id int64
		var f storedFile
		err := scan(&id, &f.name, &f.base, &f.volume, &f.parts, &f.total, &f.size, &f.packed, &f.groups)
		if k := releases[id]; err == nil && k != nil {
			k.files.add(f)
		}
		return err
	}, "SELECT release_id, filename, base, volume, parts, parts_total, size, packed, groups FROM files WHERE release_id = ANY(?)"+
		" ORDER BY release_id, size DESC, id", pq.Array(ids)); err != nil {
		return err
	}

	for _, k := range releases {
		k.describe()
	}
	if err := decideTitles(tx, releases); err != nil {
		return err
	}
	rows := newTable(len(releases))
	for _, k := range releases {
		if err := k.judge(rows); err != nil {
			return err
		}
	}
	_, err := tx.exec("UPDATE releases r SET name = u.name, search = u.search::tsvector, groups = u.groups, category = u.category, size = u.size,"+
		" files = u.files, completion = u.completion, flags = u.flags, notes = u.notes, norm = u.norm, attributes = u.attributes, quality = u.quality,"+
		" season = u.season, episode = u.episode, last_episode = u.last_episode, air_date = u.air_date, title_key = u.title_key, stored = u.stored"+
		" FROM unnest(?::bigint[], ?::text[], ?::text[], ?::text[], ?::int[], ?::bigint[], ?::int[], ?::float8[], ?::int[], ?::text[], ?::text[], ?::text[],"+
		" ?::int[], ?::int[], ?::int[], ?::int[], ?::text[], ?::text[], ?::bigint[]) AS u (id, name, search, groups, category, size, files, completion,"+
		" flags, notes, norm, attributes, quality, season, episode, last_episode, air_date, title_key, stored) WHERE r.id = u.id", rows.columns()...)
	return err
}

// table collects rows for a statement with unnest, which wants columns.
type table struct {
	numbers map[string][]int64
	texts   map[string][]string
	shares  []float64
}

func newTable(rows int) *table {
	return &table{map[string][]int64{}, map[string][]string{}, make([]float64, 0, rows)}
}

func (t *table) number(name string, value int64) { t.numbers[name] = append(t.numbers[name], value) }
func (t *table) text(name, value string)         { t.texts[name] = append(t.texts[name], storable(value)) }

func (t *table) columns() []any {
	n, x := t.numbers, t.texts
	return []any{pq.Array(n["id"]), pq.Array(x["name"]), pq.Array(x["search"]), pq.Array(x["groups"]), pq.Array(n["category"]), pq.Array(n["size"]),
		pq.Array(n["files"]), pq.Array(t.shares), pq.Array(n["flags"]), pq.Array(x["notes"]), pq.Array(x["norm"]), pq.Array(x["attributes"]),
		pq.Array(n["quality"]), pq.Array(n["season"]), pq.Array(n["episode"]), pq.Array(n["last_episode"]), pq.Array(x["air_date"]),
		pq.Array(x["title_key"]), pq.Array(n["stored"])}
}

// Rows in releases, files and the indexes need space, too, besides the articles
const (
	releaseOverhead = 1500
	fileOverhead    = 550
)

// describe reads the name.
func (k *known) describe() {
	if k.name = k.resolved; k.name == "" {
		k.name = parse.ChooseName(k.prefix, k.files.archive())
	}
	k.described = parse.Attributes{Season: -1, Episode: -1, LastEpisode: -1, Languages: []string{}}
	if k.readable = parse.NameFlags(k.name) == 0; k.readable {
		k.described = parse.Describe(k.name)
	}
}

// decideTitles settles where the title ends if the name leaves that open. An episode
// is looked up under a key of its own, so that "Ghiblies Episode 1" is independent of
// "Ghiblies Episode 2".
func decideTitles(tx conn, releases map[int64]*known) error {
	episodes := map[string][]*known{}
	for _, k := range releases {
		switch a := k.described; {
		case a.EpisodeInTitle():
			episodes[episodeKey(a)] = append(episodes[episodeKey(a)], k)
		case a.FullTitle != "" && (k.title == nil || !k.title.calls(a.FullTitle)):
			k.described = a.WithLanguage(k.asked)
		}
	}
	if len(episodes) == 0 {
		return nil
	}
	return tx.each(func(scan func(...any) error) error {
		var key string
		var film bool
		err := scan(&key, &film)
		for _, k := range episodes[key] {
			if film {
				k.described = k.described.AsFilm()
			} else {
				k.described.FullTitle = "" // an episode after all
			}
		}
		return err
	}, "SELECT k.key, coalesce(NOT t.series, FALSE) FROM title_keys k LEFT JOIN titles t ON t.id = k.title_id WHERE k.key = ANY(?)",
		pq.Array(slices.Collect(maps.Keys(episodes))))
}

func (k *known) judge(out *table) error {
	files := k.files
	base := files.archive()
	// With PAR2 it also shows when whole files are missing that no counter mentions
	filesTotal := max(k.filesTotal, len(files.names), k.expected+files.repair)

	name, readable := k.name, k.readable
	e := parse.Evidence{Name: name, Files: files.names, Contents: splitLines(k.contents), Minutes: k.minutes, Groups: files.groups}
	slices.Sort(e.Groups)
	if k.probe != "" {
		e.Media = &media.Info{}
		if err := json.Unmarshal([]byte(k.probe), e.Media); err != nil {
			return err
		}
	}
	nfo := parse.NFO{}
	if k.nfo != "" {
		nfo = parse.ReadNFO(k.nfo)
	}
	e.Minutes = cmp.Or(e.Minutes, nfo.Minutes)
	e.Described = k.described
	e.Film = k.title != nil && !k.title.Series && k.title.calls(cmp.Or(k.described.FullTitle, k.described.Title))
	named := e.Described // what the name promises, the content is measured against it

	completion := 100 * math.Min(1, float64(files.parts)/float64(max(files.partsTotal, 1))) * float64(len(files.names)) / float64(max(filesTotal, 1))
	if completion > 0 {
		e.Size = int64(float64(files.size) * 100 / completion)
	}
	flags, notes := parse.Judge(e)
	if missing := files.missing + (filesTotal-len(files.names))*files.partsTotal/max(len(files.names), 1); missing > files.recovery {
		flags |= parse.Irreparable
		notes = append(notes, parse.Note{Flag: parse.Irreparable, Message: missingText(missing, files.recovery)})
	}
	e.Described = named.Complete(e.Media, nfo, slices.Concat([]string{k.prefix, base}, e.Contents, e.Files)...)
	category := parse.Categorize(e)
	key := ""
	if parent := category / 1000; parent == 2 || parent == 5 {
		key = titleKey(e.Described, nfo)
	}
	a := e.Described
	title, others := "", a.SearchWords()
	if readable { // Nobody searches for random names, they would only bloat the search index
		title = name
		for _, other := range slices.Concat([]string{k.prefix, base}, files.extensions, files.bases) {
			if other != "" && other != name && !slices.Contains(others, other) && len(others) < 30 {
				others = append(others, other)
			}
		}
	}

	out.number("id", k.id)
	out.text("name", name)
	out.text("search", vector(title, others, a.Tags()))
	out.text("groups", strings.Join(e.Groups, ","))
	out.number("category", int64(category))
	out.number("size", files.size)
	out.number("files", int64(len(files.names)))
	out.shares = append(out.shares, math.Floor(completion*100)/100)
	out.number("flags", int64(flags))
	out.text("notes", encode(notes))
	out.text("norm", parse.Norm(name))
	out.text("attributes", encode(a))
	out.number("quality", int64(a.Quality()))
	out.number("season", int64(a.Season))
	out.number("episode", int64(a.Episode))
	out.number("last_episode", int64(a.LastEpisode))
	out.text("air_date", a.AirDate)
	out.text("title_key", key)
	out.number("stored", files.packed+int64(len(files.names))*fileOverhead+releaseOverhead)
	return nil
}

func missingText(missing, recovery int) i18n.Message {
	if recovery == 0 {
		return i18n.T("why.missing", "n", missing)
	}
	return i18n.T("why.missing_more", "n", missing, "recovery", recovery)
}

type storedFile struct {
	name, base, groups string
	volume             bool
	parts, total       int
	size, packed       int64
}

// fileSummary sums up the files of a release.
type fileSummary struct {
	names, bases      []string // the largest first
	extensions        []string // without those of archives
	groups            []string
	archives          map[string]int // volumes per archive set
	size, packed      int64
	parts, partsTotal int
	missing, recovery int // missing parts and those that can replace them
	repair            int // number of PAR2 files
}

func (sum *fileSummary) add(f storedFile) {
	sum.names, sum.bases = append(sum.names, f.name), append(sum.bases, f.base)
	if ext := parse.Extension(f.name); ext != "" && !slices.Contains(sum.extensions, ext) {
		sum.extensions = append(sum.extensions, ext)
	}
	sum.size, sum.packed = sum.size+f.size, sum.packed+f.packed
	sum.parts, sum.partsTotal = sum.parts+f.parts, sum.partsTotal+f.total
	for group := range strings.SplitSeq(f.groups, ",") {
		if !slices.Contains(sum.groups, group) {
			sum.groups = append(sum.groups, group)
		}
	}
	if f.volume {
		if sum.archives == nil {
			sum.archives = map[string]int{}
		}
		sum.archives[f.base]++
	}
	switch recovers, index := parse.Repairs(f.name); {
	case index:
		sum.repair++
	case recovers:
		sum.repair++
		sum.recovery += f.parts
	default:
		sum.missing += f.total - f.parts
		if !f.volume && parse.Extension(f.name) == "" { // a random name, that may be PAR2 as well
			sum.recovery += f.parts
		}
	}
}

// archive is the name of the largest archive set, otherwise of the largest file.
func (sum *fileSummary) archive() (base string) {
	most := 0
	for i, b := range sum.bases {
		if i == 0 || sum.archives[b] > most {
			base, most = b, sum.archives[b]
		}
	}
	return base
}

// encode writes a value as JSON; for these types that cannot fail.
func encode(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func splitLines(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == '\n' })
}
