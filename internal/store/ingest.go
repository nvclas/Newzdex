package store

import (
	"cmp"
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/parse"
)

// The same name with a greater distance in time is a new upload. But some old uploads
// come back bit by bit, a few articles every day for months. If a name is distinctive,
// its gaps are filled up for as long as a year.
const (
	window = day
	reach  = 365 * day
)

// fileRef is a file in the cache.
type fileRef struct {
	id, release int64 // 0 = not stored yet
	trash       bool  // dropped as junk
	posted      int64
	groups      string
	have        bitmap
	parts       int
	size        int64
	packed      int64
	lasting     *bool // only found out when it matters

	described *newFile  // only while the file is new
	fresh     []Segment // new articles of this batch
	touched   bool
}

// newFile is what is also needed when a file is created.
type newFile struct {
	parse.File
	digest []byte
	poster string
	total  int
	verdict
	lasting bool // a distinctive name, see reach
	again   bool // there is a file with the same subject already
}

// fileCache keeps the files of the last batches, so that not every header has to ask
// the database.
type fileCache struct {
	refs  map[string][]*fileRef
	bytes int
	mixed map[string]bool // habits of posters who mix up the counters, see turned.go
}

const (
	cacheLimit = 96 << 20
	// This is how much the part lists may grow in one batch. A few kilobytes are normal;
	// only made-up, absurd part numbers hit this limit.
	growthLimit = 32 << 20
)

func (c *fileCache) clear() {
	clear(c.refs)
	c.bytes = 0
}

func (c *fileCache) put(key string, refs []*fileRef) {
	c.refs[key] = refs
	c.bytes += len(key) + 200
	for _, ref := range refs {
		c.bytes += len(ref.have)
	}
}

type batch struct {
	tx       conn
	files    *fileCache
	settings *Settings
	group    string
	now      int64

	touched  []*fileRef
	dropped  int
	grown    int // bytes by which the part lists have grown
	matcher  matcher
	rejects  []Reject
	rejected map[string]int // log entries of this batch, per reason
}

// Ingest stores a batch of headers together with its cursor in one transaction. If
// it is interrupted, nothing gets lost and nothing is stored twice. Every step
// handles the whole batch with one query, because the way to the database takes
// longer than anything else.
func (s *Store) Ingest(group string, mark Mark, articles []nntp.Article) (dropped int, err error) {
	moved := false
	err = s.lookups(func(tx conn) error {
		if s.files.bytes > cacheLimit {
			s.files.clear()
		}
		// If a power failure loses the last batch, its cursor is gone as well, so it is
		// simply read once more
		if _, err := tx.exec("SET LOCAL synchronous_commit = off"); err != nil {
			return err
		}
		b := &batch{tx: tx, files: &s.files, settings: s.Settings(), group: group, now: time.Now().Unix(), rejected: map[string]int{}}
		var err error
		if err = b.run(articles); err != nil {
			return err
		}
		dropped = b.dropped
		moved, err = setMark(tx, group, mark)
		if err != nil {
			return err
		}
		_, err = tx.exec("UPDATE groups SET headers = headers + ?, dropped = dropped + ? WHERE name = ?", len(articles), dropped, group)
		return err
	})
	if err == nil && moved {
		err = ErrMoved
	}
	return dropped, err
}

func (b *batch) run(articles []nntp.Article) error {
	parts := make([]parse.Part, len(articles))
	keys := make([]string, len(articles)) // empty = dropped
	var fresh []int                       // headers of files that are not in the cache
	count := map[string]int{}             // how many each of these files has
	var buf []byte
	for i := range articles {
		art := &articles[i]
		part, ok := parse.SplitPart(art.Subject)
		if !ok {
			b.dropped++
			continue
		}
		if buf = appendKey(buf[:0], art.Poster, part); i > 0 && string(buf) == keys[i-1] { // most of the time the next header belongs to the same file
			keys[i] = keys[i-1]
		} else {
			keys[i] = string(buf)
		}
		if _, known := b.files.refs[keys[i]]; !known {
			fresh = append(fresh, i)
			count[keys[i]]++
		}
		parts[i] = part
	}
	if err := b.turn(articles, parts, keys, fresh, count); err != nil {
		return err
	}
	unknown := make([]string, 0, len(count))
	for _, i := range fresh {
		if _, known := b.files.refs[keys[i]]; !known && (len(unknown) == 0 || unknown[len(unknown)-1] != keys[i]) {
			unknown = append(unknown, keys[i])
		}
	}
	if err := b.load(unknown); err != nil {
		return err
	}
	for i := range articles {
		if keys[i] == "" {
			continue
		}
		ref := b.file(keys[i], &articles[i], parts[i])
		grows := max(0, parts[i].Number/8+1-len(ref.have))
		if ref.trash || b.grown+grows > growthLimit {
			b.dropped++
			continue
		}
		b.grown, b.files.bytes = b.grown+grows, b.files.bytes+grows
		if !ref.touched {
			ref.touched = true
			b.touched = append(b.touched, ref)
		}
		if ref.have.add(parts[i].Number) {
			ref.parts++
			ref.size += articles[i].Size
			ref.fresh = append(ref.fresh, Segment{parts[i].Number, articles[i].MessageID, articles[i].Size})
		}
	}
	if err := b.save(); err != nil {
		return err
	}
	return b.log()
}

// appendKey adds what all articles of a file have in common.
func appendKey(buf []byte, poster string, part parse.Part) []byte {
	buf = append(append(buf, poster...), 0)
	buf = append(append(buf, part.Head...), 0)
	return append(strconv.AppendInt(buf, int64(part.Total), 10), part.Tail...)
}

func digest(parts ...string) []byte {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return sum[:16]
}

// load brings known files into the cache.
func (b *batch) load(keys []string) error {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	digests, byDigest, found := make([][]byte, len(keys)), map[string]string{}, map[string][]*fileRef{}
	for i, key := range keys {
		digests[i] = digest(key)
		byDigest[string(digests[i])] = key
	}
	if len(keys) > 0 {
		if err := b.tx.each(func(scan func(...any) error) error {
			var key, have []byte
			ref := &fileRef{}
			err := scan(&key, &ref.id, &ref.release, &ref.posted, &ref.groups, &have, &ref.parts, &ref.size, &ref.packed)
			ref.have = have
			found[byDigest[string(key)]] = append(found[byDigest[string(key)]], ref)
			return err
		}, "SELECT key, id, release_id, posted, groups, have, parts, size, packed FROM files WHERE key = ANY(?)", pq.Array(digests)); err != nil {
			return err
		}
	}
	for _, key := range keys {
		slices.SortFunc(found[key], func(x, y *fileRef) int { return cmp.Compare(x.id, y.id) })
		b.files.put(key, found[key])
	}
	return nil
}

// file returns the file for a header and creates it if necessary.
func (b *batch) file(key string, art *nntp.Article, part parse.Part) *fileRef {
	known := b.files.refs[key]
	if len(known) > 1 && known[0].isLasting(part) { // several copies, the gaps of the first one go first
		if gap := awaiting(known, art.Date, part.Number); gap != nil {
			return gap
		}
	}
	for _, ref := range known {
		if distance := ref.posted - art.Date; distance <= window && distance >= -window {
			return ref
		}
	}
	ref := &fileRef{posted: art.Date, groups: b.group}
	if file := b.accept(art, part); file == nil {
		ref.trash = true
	} else {
		lasting := parse.Distinctive(parse.ChooseName(file.Prefix, file.Base))
		if gap := awaiting(known, art.Date, part.Number); lasting && gap != nil {
			return gap
		}
		ref.described = &newFile{*file, digest(key), art.Poster, part.Total, b.settings.wishes.judge(file), lasting, len(known) > 0}
	}
	b.files.put(key, append(known, ref))
	return ref
}

// awaiting returns the fullest of the files that still lack an article.
func awaiting(files []*fileRef, date int64, number int) (fullest *fileRef) {
	for _, ref := range files {
		if !ref.trash && max(ref.posted-date, date-ref.posted) <= reach && !ref.have.has(number) && (fullest == nil || ref.parts > fullest.parts) {
			fullest = ref
		}
	}
	return fullest
}

// isLasting tells whether the subject is distinctive, see reach.
func (r *fileRef) isLasting(part parse.Part) bool {
	if r.lasting == nil {
		file, _ := part.Describe()
		lasting := parse.Distinctive(parse.ChooseName(file.Prefix, file.Base))
		r.lasting = &lasting
	}
	return *r.lasting
}

// accept rates a new file by its subject; nil means dropped.
func (b *batch) accept(art *nntp.Article, part parse.Part) *parse.File {
	filter := b.settings.Filter
	if entry := blockedBy(filter.BlockedPosters, art.Poster); entry != "" {
		b.reject(art.Subject, art.Poster, "blocked", entry, rejectsPerBatch)
		return nil
	}
	for _, re := range b.settings.exclude {
		if re.MatchString(art.Subject) {
			b.reject(art.Subject, art.Poster, "excluded", strings.TrimPrefix(re.String(), "(?i)"), rejectsPerBatch)
			return nil
		}
	}
	file, ok := part.Describe()
	if !ok { // text post
		return nil
	}
	if flags := file.Unreadable(); (filter.Unreadable || len(b.settings.wishes) > 0) && !filter.resolving() && flags != 0 {
		b.reject(art.Subject, art.Poster, flagNamesFor(flags)[0], "", unreadablePerBatch)
		return nil
	}
	return &file
}

// reject notes at most limit entries per batch and reason for the log.
func (b *batch) reject(subject, poster, reason, detail string, limit int) {
	if b.rejected[reason]++; b.rejected[reason] <= limit {
		b.rejects = append(b.rejects, Reject{Time: b.now, Group: b.group, Name: subject, Poster: poster, Reasons: []string{reason}, Detail: i18n.Text{Message: i18n.Raw(detail)}})
	}
}

func (b *batch) log() error {
	if len(b.rejects) == 0 {
		return nil
	}
	return logRejects(b.tx, b.rejects)
}

// save writes everything that the batch has changed.
func (b *batch) save() error {
	if len(b.touched) == 0 {
		return nil
	}
	var added, changed []*fileRef
	for _, ref := range b.touched {
		if ref.described != nil {
			added = append(added, ref)
		} else {
			changed = append(changed, ref)
		}
	}
	if err := b.matcher.assign(b.tx, added, b.settings.wishes, b.now); err != nil {
		return err
	}
	added = b.discard(added)
	b.touched = b.discard(b.touched)
	if len(b.touched) == 0 {
		return nil
	}
	ids, err := reserveIDs(b.tx, "files", len(added))
	if err != nil {
		return err
	}
	for i, ref := range added {
		ref.id = ids[i]
	}

	var packed []int64
	var packs [][]byte
	for _, ref := range b.touched {
		if len(ref.fresh) > 0 {
			data := pack(quickly, ref.fresh)
			ref.packed += int64(len(data))
			packed, packs = append(packed, ref.id), append(packs, data)
		}
		if !strings.Contains(","+ref.groups+",", ","+b.group+",") {
			ref.groups += "," + b.group
		}
	}
	if err := insertFiles(b.tx, added); err != nil {
		return err
	}
	if err := updateFiles(b.tx, changed); err != nil {
		return err
	}
	if _, err := b.tx.exec("INSERT INTO packs SELECT * FROM unnest(?::bigint[], ?::bytea[])", pq.Array(packed), pq.Array(packs)); err != nil {
		return err
	}

	releases := map[int64]struct{}{}
	for _, ref := range b.touched {
		releases[ref.release] = struct{}{}
		ref.described, ref.fresh, ref.touched = nil, nil, false
	}
	list := make([]int64, 0, len(releases))
	for id := range releases {
		list = append(list, id)
	}
	slices.Sort(list)
	if _, err := b.tx.exec("UPDATE releases SET updated = ? WHERE id = ANY(?)", b.now, pq.Array(list)); err != nil {
		return err
	}
	return refresh(b.tx, list)
}

// discard takes out what was dropped while matching.
func (b *batch) discard(files []*fileRef) []*fileRef {
	return slices.DeleteFunc(files, func(ref *fileRef) bool {
		if ref.trash && ref.described != nil {
			b.dropped += len(ref.fresh)
			b.reject(ref.described.Subject, ref.described.poster, "unwanted", "", unreadablePerBatch)
			ref.described, ref.fresh, ref.have, ref.touched = nil, nil, nil, false
		}
		return ref.trash
	})
}

// insertFiles passes each column as an array, so the whole batch goes into one statement.
func insertFiles(tx conn, files []*fileRef) error {
	if len(files) == 0 {
		return nil
	}
	n := len(files)
	ids, releases, sizes, packed, posted := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	numbers, parts, totals := make([]int64, n), make([]int64, n), make([]int64, n)
	keys, have := make([][]byte, n), make([][]byte, n)
	subjects, names, bases, groups := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	volumes := make([]bool, n)
	for i, ref := range files {
		f := ref.described
		ids[i], releases[i], sizes[i], packed[i], posted[i] = ref.id, ref.release, ref.size, ref.packed, ref.posted
		numbers[i], parts[i], totals[i] = int64(f.Number), int64(ref.parts), int64(f.total)
		keys[i], have[i] = f.digest, ref.have
		subjects[i], names[i], bases[i], groups[i] = storable(f.Subject), storable(f.Name), storable(f.Base), ref.groups
		volumes[i] = f.Volume
	}
	_, err := tx.exec("INSERT INTO files (id, release_id, key, subject, filename, base, volume, number, groups, parts, parts_total, have, size, packed, posted)"+
		" SELECT * FROM unnest(?::bigint[], ?::bigint[], ?::bytea[], ?::text[], ?::text[], ?::text[], ?::boolean[], ?::int[], ?::text[], ?::int[],"+
		" ?::int[], ?::bytea[], ?::bigint[], ?::bigint[], ?::bigint[])",
		pq.Array(ids), pq.Array(releases), pq.Array(keys), pq.Array(subjects), pq.Array(names), pq.Array(bases), pq.Array(volumes), pq.Array(numbers),
		pq.Array(groups), pq.Array(parts), pq.Array(totals), pq.Array(have), pq.Array(sizes), pq.Array(packed), pq.Array(posted))
	return err
}

func updateFiles(tx conn, files []*fileRef) error {
	if len(files) == 0 {
		return nil
	}
	n := len(files)
	ids, parts, sizes, packed := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	have, groups := make([][]byte, n), make([]string, n)
	for i, ref := range files {
		ids[i], parts[i], sizes[i], packed[i], have[i], groups[i] = ref.id, int64(ref.parts), ref.size, ref.packed, ref.have, ref.groups
	}
	_, err := tx.exec("UPDATE files f SET parts = n.parts, size = n.size, packed = n.packed, have = n.have, groups = n.groups"+
		" FROM unnest(?::bigint[], ?::int[], ?::bigint[], ?::bigint[], ?::bytea[], ?::text[]) AS n (id, parts, size, packed, have, groups) WHERE f.id = n.id",
		pq.Array(ids), pq.Array(parts), pq.Array(sizes), pq.Array(packed), pq.Array(have), pq.Array(groups))
	return err
}

// reserveIDs fetches IDs in advance, so that rows of different tables can refer to
// each other without asking again.
func reserveIDs(tx conn, table string, count int) ([]int64, error) {
	if count == 0 {
		return nil, nil
	}
	return tx.ids("SELECT nextval(pg_get_serial_sequence(?, 'id')) FROM generate_series(1, ?)", table, count)
}
