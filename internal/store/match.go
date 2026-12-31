package store

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"newzdex/internal/parse"
)

// matcher assigns new files to releases: first by archive name, then by title. It
// loads all candidates of a batch at once and decides in memory.
type matcher struct {
	byKey    map[string][]*candidate
	releases map[int64]*candidate
}

type candidate struct {
	id                 int64
	posted, lastPosted int64
	prefix             string
	wanted             bool // matches the wanted terms
	files              []member
	guid, poster       string // only for new ones
	total              int
	isNew, changed     bool
}

// member is what counts about a file when it is matched.
type member struct {
	number     int
	name, base string
	volume     bool
}

const (
	maxCandidates = 20
	// A release gets a file at least once per window. So one that is up to two of them
	// away has one of its days within this distance.
	nearbyDays = 3
)

// keysOf returns the keys of a file, the more specific one first.
func keysOf(f *newFile) (keys [][]byte) {
	total, prefix := strconv.Itoa(f.Total), strings.ToLower(f.Prefix)
	// Short names like "cd1" are ambiguous, so the title text counts as well
	title := prefix
	if f.Volume && len(f.Base) >= 8 {
		title = ""
	}
	keys = [][]byte{digest("base", f.poster, total, strings.ToLower(f.Base), title)}
	if f.Prefix != "" || f.File.Total > 1 {
		keys = append(keys, digest("title", f.poster, total, prefix))
	}
	return keys
}

// assign enters a release for all new files and stores new releases and keys.
// Anything unwanted is only accepted if it belongs to something wanted, like the NFO
// or the sample video; otherwise it counts as junk.
func (m *matcher) assign(tx conn, files []*fileRef, wishes wishes, now int64) error {
	if len(files) == 0 {
		return nil
	}
	slices.SortStableFunc(files, func(a, b *fileRef) int { return cmp.Compare(a.described.verdict, b.described.verdict) })
	m.byKey, m.releases = map[string][]*candidate{}, map[int64]*candidate{}
	keys := make([][][]byte, len(files))
	for i, ref := range files {
		keys[i] = keysOf(ref.described)
	}
	if err := m.load(tx, files, keys, wishes); err != nil {
		return err
	}
	ids, err := reserveIDs(tx, "releases", len(files)) // there will not be more
	if err != nil {
		return err
	}
	type link struct {
		key          string
		day, release int64
	}
	links := map[link]struct{}{}
	for i, ref := range files {
		found := m.find(ref, keys[i])
		f := ref.described
		if f.verdict == unwanted && (found == nil || !found.wanted) {
			ref.trash = true
			continue
		}
		if found == nil {
			guid := make([]byte, 16)
			rand.Read(guid)
			found = &candidate{id: ids[0], posted: ref.posted, lastPosted: ref.posted, prefix: f.Prefix, guid: hex.EncodeToString(guid),
				poster: f.poster, total: f.File.Total, isNew: true}
			ids = ids[1:]
			m.releases[found.id] = found
		}
		found.posted, found.lastPosted = min(found.posted, ref.posted), max(found.lastPosted, ref.posted)
		found.prefix, found.changed = cmp.Or(found.prefix, f.Prefix), true
		found.wanted = found.wanted || f.verdict == wanted
		found.files = append(found.files, member{f.Number, f.Name, f.Base, f.Volume})
		for _, key := range keys[i] {
			if list := m.byKey[string(key)]; !slices.Contains(list, found) {
				m.byKey[string(key)] = append(list, found)
			}
			links[link{string(key), ref.posted / day, found.id}] = struct{}{}
		}
		ref.release = found.id
	}
	if err := m.save(tx, now); err != nil {
		return err
	}
	linkKeys, linkDays, linkIDs := make([][]byte, 0, len(links)), make([]int64, 0, len(links)), make([]int64, 0, len(links))
	for l := range links {
		linkKeys, linkDays, linkIDs = append(linkKeys, []byte(l.key)), append(linkDays, l.day), append(linkIDs, l.release)
	}
	_, err = tx.exec("INSERT INTO release_days SELECT * FROM unnest(?::bytea[], ?::int[], ?::bigint[]) ON CONFLICT DO NOTHING",
		pq.Array(linkKeys), pq.Array(linkDays), pq.Array(linkIDs))
	return err
}

func (m *matcher) load(tx conn, files []*fileRef, keys [][][]byte, wishes wishes) error {
	var wanted [][]byte
	var dates []int64
	seen := map[string]bool{}
	var days, seconds []int64 // how far to look
	for i, ref := range files {
		for _, key := range keys[i] {
			if !seen[string(key)] {
				seen[string(key)] = true
				wanted, dates = append(wanted, key), append(dates, ref.posted)
				if ref.described.lasting {
					days, seconds = append(days, reach/day), append(seconds, reach)
				} else {
					days, seconds = append(days, nearbyDays), append(seconds, 2*window)
				}
			}
		}
	}
	if err := tx.each(func(scan func(...any) error) error {
		var key []byte
		c := &candidate{}
		if err := scan(&key, &c.id, &c.posted, &c.lastPosted, &c.prefix, &c.wanted); err != nil {
			return err
		}
		if known := m.releases[c.id]; known != nil {
			c = known
		} else {
			m.releases[c.id] = c
		}
		m.byKey[string(key)] = append(m.byKey[string(key)], c)
		return nil
	}, "SELECT w.key, c.* FROM unnest(?1::bytea[], ?2::bigint[], ?3::bigint[], ?4::bigint[]) AS w (key, date, days, seconds) CROSS JOIN LATERAL ("+
		"SELECT r.id, r.posted, r.last_posted, r.prefix, "+wishes.condition()+" FROM"+
		" (SELECT DISTINCT release_id FROM release_days WHERE key = w.key AND day BETWEEN w.date / ?5 - w.days AND w.date / ?5 + w.days) k JOIN releases r ON r.id = k.release_id"+
		" WHERE r.posted <= w.date + w.seconds AND r.last_posted >= w.date - w.seconds ORDER BY abs(r.last_posted - w.date), r.id LIMIT ?6) c",
		pq.Array(wanted), pq.Array(dates), pq.Array(days), pq.Array(seconds), day, maxCandidates); err != nil {
		return err
	}
	if len(m.releases) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(m.releases))
	for id := range m.releases {
		ids = append(ids, id)
	}
	return tx.each(func(scan func(...any) error) error {
		var id int64
		var f member
		err := scan(&id, &f.number, &f.name, &f.base, &f.volume)
		if err == nil {
			m.releases[id].files = append(m.releases[id].files, f)
		}
		return err
	}, "SELECT release_id, number, filename, base, volume FROM files WHERE release_id = ANY(?)", pq.Array(ids))
}

func (m *matcher) find(ref *fileRef, keys [][]byte) *candidate {
	f := ref.described
	distance := func(c *candidate) int64 { return max(c.lastPosted-ref.posted, ref.posted-c.lastPosted) }
	near := func(c *candidate) bool { return c.posted <= ref.posted+window && c.lastPosted >= ref.posted-window }
	for i, key := range keys {
		list := slices.DeleteFunc(slices.Clone(m.byKey[string(key)]), func(c *candidate) bool {
			return f.again && c.contains(f) || !near(c) && !(f.lasting && c.lacks(f))
		})
		slices.SortFunc(list, func(a, b *candidate) int {
			if f.lasting && len(a.files) != len(b.files) {
				return len(b.files) - len(a.files) // fill the gaps of the first copy first
			}
			return cmp.Or(cmp.Compare(distance(a), distance(b)), cmp.Compare(a.id, b.id))
		})
		for _, c := range list {
			if i == 0 && near(c) || c.fits(f) {
				return c
			}
		}
	}
	return nil
}

func (c *candidate) contains(f *newFile) bool {
	return slices.ContainsFunc(c.files, func(other member) bool { return other.name == f.Name })
}

// lacks tells whether a file completes a release that got its last one long ago.
func (c *candidate) lacks(f *newFile) bool {
	if !strings.EqualFold(c.prefix, f.Prefix) || c.contains(f) {
		return false
	}
	archive := func(other member) bool { return other.volume }
	same := func(other member) bool { return other.volume && strings.EqualFold(other.base, f.Base) }
	return !f.Volume || !slices.ContainsFunc(c.files, archive) || slices.ContainsFunc(c.files, same) // the next episode has another one
}

// fits decides whether a file with the same title or the same counter belongs to the
// release or to another upload of the same poster.
func (c *candidate) fits(f *newFile) bool {
	hidden := f.Prefix == "" && parse.IsObfuscated(f.Base)
	bases := map[string]bool{}
	for _, other := range c.files {
		if f.Number >= 0 && other.number == f.Number && other.name != f.Name {
			return false // the place in the file counter is taken already
		}
		if hidden { // every file has a random name of its own, then only the counter connects them
			if bases[other.base] || !parse.IsObfuscated(other.base) {
				return false
			}
			bases[other.base] = true
		} else if f.Prefix == "" && f.Volume && other.volume && !strings.EqualFold(other.base, f.Base) {
			return false // a different archive set without a common title
		} else if f.Advert && !strings.EqualFold(other.base, f.Base) && parse.Distinctive(f.Base) && parse.Distinctive(other.base) &&
			!parse.IsSample(f.Base) && !parse.IsSample(other.base) {
			return false // the NFO of the next film
		}
	}
	return !hidden || len(c.files) > 0
}

func (m *matcher) save(tx conn, now int64) error {
	var ids, posted, last, totals []int64
	var guids, prefixes, posters []string
	var oldIDs, oldPosted, oldLast []int64
	var oldPrefixes []string
	for _, c := range m.releases {
		switch {
		case c.isNew:
			ids, posted, last, totals = append(ids, c.id), append(posted, c.posted), append(last, c.lastPosted), append(totals, int64(c.total))
			guids, prefixes, posters = append(guids, c.guid), append(prefixes, storable(c.prefix)), append(posters, storable(c.poster))
		case c.changed:
			oldIDs, oldPosted, oldLast = append(oldIDs, c.id), append(oldPosted, c.posted), append(oldLast, c.lastPosted)
			oldPrefixes = append(oldPrefixes, storable(c.prefix))
		}
	}
	if _, err := tx.exec("INSERT INTO releases (id, guid, prefix, poster, files_total, posted, last_posted, updated) SELECT u.*, ?::bigint FROM"+
		" unnest(?::bigint[], ?::text[], ?::text[], ?::text[], ?::int[], ?::bigint[], ?::bigint[]) u",
		now, pq.Array(ids), pq.Array(guids), pq.Array(prefixes), pq.Array(posters), pq.Array(totals), pq.Array(posted), pq.Array(last)); err != nil {
		return err
	}
	_, err := tx.exec("UPDATE releases r SET posted = u.posted, last_posted = u.last_posted, prefix = u.prefix FROM"+
		" unnest(?::bigint[], ?::bigint[], ?::bigint[], ?::text[]) AS u (id, posted, last_posted, prefix) WHERE r.id = u.id",
		pq.Array(oldIDs), pq.Array(oldPosted), pq.Array(oldLast), pq.Array(oldPrefixes))
	return err
}
