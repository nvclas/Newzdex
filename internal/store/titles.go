package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"newzdex/internal/parse"
)

const (
	knownTitleDays   = 180 // after this an entry is looked up again
	unknownTitleDays = 7
)

// Title is a film or a series with its IDs in the film databases.
type Title struct {
	Series  bool   `json:"series"`
	Name    string `json:"name"`
	Year    int    `json:"year"`
	IMDb    string `json:"imdb"` // "tt" and digits
	TVDB    int    `json:"tvdb"`
	TMDB    int    `json:"tmdb"`
	TVmaze  int    `json:"tvmaze"`
	Minutes int    `json:"minutes"` // runtime, 0 = unknown

	Original string `json:"original"` // title in the language of its country
}

// IDKey is the key for an ID. source is imdb, tvdb, tmdb or tvmaze.
func IDKey(source string, series bool, id string) string {
	if source == "tmdb" { // numbers films and series separately
		source = map[bool]string{false: "tmdb-movie", true: "tmdb-tv"}[series]
	}
	return source + ":" + id
}

// NameKey is the key for a name: series without, films with the year.
func NameKey(series bool, name string, year int) string {
	name = strings.ToLower(strings.Join(parse.Words(foldName.Replace(strings.ToLower(name))), " "))
	switch {
	case name == "":
		return ""
	case series:
		return "tv:" + name
	}
	return "movie:" + name + ":" + strconv.Itoa(year)
}

// Everyone writes umlauts differently, and almost everyone omits apostrophes.
var foldName = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "é", "e", "è", "e", "ê", "e", "á", "a", "à", "a",
	"ó", "o", "ô", "o", "í", "i", "ñ", "n", "ç", "c", "&", " and ", "'", "", "’", "")

// titleKey takes an ID from the NFO, otherwise the name. For series the IMDb number
// often means the single episode, so it counts last.
func titleKey(a parse.Attributes, nfo parse.NFO) string {
	series := a.Series() || nfo.Series
	named := NameKey(series, cmp.Or(a.FullTitle, a.Title), a.Year) // stays the same whatever the decision is
	if a.EpisodeInTitle() {
		named = episodeKey(a)
	}
	switch {
	case nfo.TVDB > 0:
		return IDKey("tvdb", true, strconv.Itoa(nfo.TVDB))
	case nfo.TMDB > 0:
		return IDKey("tmdb", series, strconv.Itoa(nfo.TMDB))
	case nfo.TVmaze > 0:
		return IDKey("tvmaze", true, strconv.Itoa(nfo.TVmaze))
	case nfo.IMDb != "" && (!series || named == ""):
		return IDKey("imdb", series, nfo.IMDb)
	}
	return named
}

// EpisodeSource starts the keys of releases that may be a film with "Episode 2" in its
// title. If there is none, they move to the key of the series.
const EpisodeSource = "episode"

func episodeKey(a parse.Attributes) string {
	return EpisodeSource + NameKey(true, a.FullTitle, 0)[len("tv"):]
}

// calls tells whether the title really goes by this name.
func (t Title) calls(name string) bool {
	name = " " + NameKey(true, name, 0)[len("tv:"):] + " "
	return slices.ContainsFunc([]string{t.Name, t.Original}, func(known string) bool {
		_, words, _ := strings.Cut(NameKey(true, known, 0), ":")
		return strings.Contains(" "+words+" ", name)
	})
}

// ids are the keys for all known IDs.
func (t Title) ids() (keys []string) {
	if t.IMDb != "" {
		keys = append(keys, IDKey("imdb", t.Series, t.IMDb))
	}
	for _, id := range []struct {
		source string
		number int
	}{{"tvdb", t.TVDB}, {"tmdb", t.TMDB}, {"tvmaze", t.TVmaze}} {
		if id.number > 0 {
			keys = append(keys, IDKey(id.source, t.Series, strconv.Itoa(id.number)))
		}
	}
	return keys
}

// titleFromKey reconstructs what a key alone reveals.
func titleFromKey(key string) (t Title, ok bool) {
	source, id, _ := strings.Cut(key, ":")
	number, _ := strconv.Atoi(id)
	switch source {
	case "imdb":
		t.IMDb = id
	case "tvdb":
		t.TVDB, t.Series = number, true
	case "tvmaze":
		t.TVmaze, t.Series = number, true
	case "tmdb-movie":
		t.TMDB = number
	case "tmdb-tv":
		t.TMDB, t.Series = number, true
	default:
		return t, false
	}
	return t, true
}

const titleColumns = "t.series, t.name, t.year, t.imdb, t.tvdb, t.tmdb, t.tvmaze, t.minutes, t.original"

func scanTitle(scan func(...any) error) (t Title, err error) {
	err = scan(&t.Series, &t.Name, &t.Year, &t.IMDb, &t.TVDB, &t.TMDB, &t.TVmaze, &t.Minutes, &t.Original)
	return t, err
}

func (s *Store) attachTitle(r *Release) error {
	if r.titleKey == "" {
		return nil
	}
	t, err := scanTitle(s.db.row("SELECT "+titleColumns+" FROM title_keys k JOIN titles t ON t.id = k.title_id WHERE k.key = ?", r.titleKey).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		if known, ok := titleFromKey(r.titleKey); ok { // not looked up yet, then the NFO has its say
			text, err := s.NFO(r.ID)
			if err != nil {
				return err
			}
			nfo := parse.ReadNFO(text)
			known.IMDb = cmp.Or(known.IMDb, nfo.IMDb)
			known.TVDB, known.TMDB, known.TVmaze = cmp.Or(known.TVDB, nfo.TVDB), cmp.Or(known.TMDB, nfo.TMDB), cmp.Or(known.TVmaze, nfo.TVmaze)
			r.Title = &known
		}
		return nil
	}
	r.Title = &t
	return err
}

// TitleKeys returns for one key all that mean the same film or series. known is
// false if nobody has looked for it yet.
func (s *Store) TitleKeys(key string) (keys []string, known bool, err error) {
	keys = []string{key}
	err = s.db.each(func(scan func(...any) error) error {
		var other string
		err := scan(&other)
		known = true
		if other != key {
			keys = append(keys, other)
		}
		return err
	}, "SELECT coalesce(o.key, k.key) FROM title_keys k LEFT JOIN title_keys o ON o.title_id = k.title_id WHERE k.key = ?", key)
	return keys, known, err
}

// PendingTitle is a name or an ID that still has to be looked up.
type PendingTitle struct {
	Key        string
	Attributes parse.Attributes
}

// PendingTitles returns what appears in visible releases and has not been looked up
// yet or is outdated, newest first.
func (s *Store) PendingTitles(limit int) (list []PendingTitle, err error) {
	junk, args := junkClause(s.Settings().Filter)
	now := time.Now().Unix()
	err = s.db.each(func(scan func(...any) error) error {
		var p PendingTitle
		var attributes []byte
		if err := scan(&p.Key, &attributes); err != nil {
			return err
		}
		list = append(list, p)
		return json.Unmarshal(attributes, &list[len(list)-1].Attributes)
	}, "SELECT title_key, attributes FROM (SELECT DISTINCT ON (r.title_key) r.title_key, r.attributes, r.posted"+
		" FROM releases r LEFT JOIN title_keys k ON k.key = r.title_key"+
		" WHERE r.title_key <> '' AND (k.key IS NULL OR k.fetched < CASE WHEN k.title_id IS NULL THEN ?::bigint ELSE ?::bigint END) AND NOT "+junk+
		" ORDER BY r.title_key, r.posted DESC) p ORDER BY posted DESC LIMIT ?",
		append(append([]any{now - unknownTitleDays*day, now - knownTitleDays*day}, args...), limit)...)
	return list, err
}

// SaveTitle remembers the result of a lookup; nil means that there is nothing.
// Affected releases are rated again, because now the runtime is known.
func (s *Store) SaveTitle(key string, t *Title) error {
	now := time.Now().Unix()
	return s.index(false, func(tx conn) error {
		const remember = "INSERT INTO title_keys VALUES (?, ?, ?) ON CONFLICT (key) DO UPDATE SET title_id = excluded.title_id, fetched = excluded.fetched"
		if t == nil {
			if _, err := tx.exec("INSERT INTO title_keys VALUES (?, NULL, ?) ON CONFLICT (key) DO UPDATE SET fetched = excluded.fetched", key, now); err != nil {
				return err
			}
			ids, err := tx.ids("SELECT id FROM releases WHERE title_key = ? AND attributes LIKE '%\"full_title\":%'", key)
			if err != nil || len(ids) == 0 {
				return err
			}
			return refresh(tx, ids) // this decides on their title as well
		}
		var id int64
		for _, known := range t.ids() { // perhaps already known under another ID
			if err := tx.row("SELECT coalesce(max(title_id), 0) FROM title_keys WHERE key = ?", known).Scan(&id); err != nil {
				return err
			}
			if id != 0 {
				break
			}
		}
		values := []any{t.Series, t.Name, t.Year, t.IMDb, t.TVDB, t.TMDB, t.TVmaze, t.Minutes, t.Original}
		if id == 0 {
			if err := tx.row("INSERT INTO titles (series, name, year, imdb, tvdb, tmdb, tvmaze, minutes, original) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id",
				values...).Scan(&id); err != nil {
				return err
			}
		} else if _, err := tx.exec("UPDATE titles SET series = ?, name = ?, year = ?, imdb = coalesce(nullif(?::text, ''), imdb),"+
			" tvdb = coalesce(nullif(?::int, 0), tvdb), tmdb = coalesce(nullif(?::int, 0), tmdb), tvmaze = coalesce(nullif(?::int, 0), tvmaze),"+
			" minutes = coalesce(nullif(?::int, 0), minutes),"+
			" original = coalesce(nullif(?::text, ''), original) WHERE id = ?", append(values, id)...); err != nil {
			return err
		}
		keys := append(t.ids(), key)
		for _, k := range keys {
			if _, err := tx.exec(remember, k, id, now); err != nil {
				return err
			}
		}
		// There may be something else under the name already, then it stays that way
		if named := NameKey(t.Series, t.Name, t.Year); named != "" {
			keys = append(keys, named)
			if _, err := tx.exec(remember+" WHERE title_keys.title_id IS NULL", named, id, now); err != nil {
				return err
			}
		}
		ids, err := tx.ids("SELECT id FROM releases WHERE title_key = ANY(?)", pq.Array(keys))
		if err != nil {
			return err
		}
		return refresh(tx, ids)
	})
}
