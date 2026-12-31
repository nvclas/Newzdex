package store

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"newzdex/internal/nntp"
	"newzdex/internal/parse"
)

// readAgainTurned sends stored articles through the ingest once more if they were taken
// for files of their own.
func (s *Store) readAgainTurned(ctx context.Context) error {
	ids, err := s.db.ids("SELECT release_id FROM files GROUP BY release_id HAVING max(parts) = 1"+
		" AND (min(parts_total) > 1 OR count(*) >= ? AND min(filename) = max(filename)) ORDER BY release_id", enoughSame)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		log.Printf("Putting the articles of %d releases together again", len(ids))
	}
	for some := range slices.Chunk(ids, 20) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.lookups(func(tx conn) error { return s.readAgain(tx, some) }); err != nil {
			return err
		}
	}
	return nil
}

// readAgainAdverts takes uploads apart that became one release, because the same
// advertisement was taken for their title.
func (s *Store) readAgainAdverts(ctx context.Context) error {
	var mixed, single []int64
	if err := s.db.each(func(scan func(...any) error) error {
		var id int64
		var prefix, base string
		var bases int
		if err := scan(&id, &prefix, &base, &bases); err != nil || !parse.Advert(prefix, base) {
			return err
		}
		if bases > 1 {
			mixed = append(mixed, id)
		} else {
			single = append(single, id)
		}
		return nil
	}, "SELECT r.id, r.prefix, max(f.base), count(DISTINCT lower(f.base)) FROM releases r JOIN files f ON f.release_id = r.id WHERE r.prefix <> '' GROUP BY r.id ORDER BY r.id"); err != nil {
		return err
	}
	if len(mixed) > 0 {
		log.Printf("Taking %d releases apart that had an advertisement as their title", len(mixed))
	}
	for some := range slices.Chunk(mixed, 20) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.lookups(func(tx conn) error { return s.readAgain(tx, some) }); err != nil {
			return err
		}
	}
	_, err := s.db.exec("UPDATE releases SET prefix = '' WHERE id = ANY(?)", pq.Array(single))
	return err
}

// readAgain puts releases together anew. It keeps everything: whether something is
// wanted was decided when it was read, and cleaning up is up to Purge.
func (s *Store) readAgain(tx conn, releases []int64) error {
	settings := *s.Settings()
	settings.wishes, settings.Filter.Include, settings.Filter.Unreadable = nil, nil, false
	byGroup := map[string][]nntp.Article{}
	if err := tx.each(func(scan func(...any) error) error {
		var poster, subject, groups string
		var data []byte
		var total int
		var posted int64
		if err := scan(&poster, &subject, &groups, &total, &posted, &data); err != nil {
			return err
		}
		segments, err := unpack(data)
		if err != nil {
			return err
		}
		part, _ := parse.SplitPart(subject)
		for _, segment := range segments {
			part.Number, part.Total = segment.Number, total
			for group := range strings.SplitSeq(groups, ",") {
				byGroup[group] = append(byGroup[group], nntp.Article{Subject: part.Subject(), Poster: poster, Date: posted, MessageID: segment.MessageID, Size: segment.Size})
			}
		}
		return nil
	}, "SELECT r.poster, f.subject, f.groups, f.parts_total, f.posted, p.data FROM releases r JOIN files f ON f.release_id = r.id JOIN packs p ON p.file_id = f.id"+
		" WHERE r.id = ANY(?) ORDER BY f.id", pq.Array(releases)); err != nil {
		return err
	}
	if _, err := tx.exec("DELETE FROM releases WHERE id = ANY(?)", pq.Array(releases)); err != nil {
		return err
	}
	s.files.clear()
	for group, articles := range byGroup {
		b := &batch{tx: tx, files: &s.files, settings: &settings, group: group, now: time.Now().Unix(), rejected: map[string]int{}}
		if err := b.run(articles); err != nil {
			return err
		}
	}
	return nil
}

// readAgainScattered joins the pieces of uploads that came back bit by bit.
func (s *Store) readAgainScattered(ctx context.Context) error {
	var uploads [][]int64
	last := ""
	if err := s.db.each(func(scan func(...any) error) error {
		var id int64
		var name, poster, norm string
		if err := scan(&id, &name, &poster, &norm); err != nil || !parse.Distinctive(name) {
			return err
		}
		if upload := poster + "\x00" + norm; upload != last {
			uploads, last = append(uploads, nil), upload
		}
		uploads[len(uploads)-1] = append(uploads[len(uploads)-1], id)
		return nil
	}, "SELECT id, name, poster, norm FROM releases WHERE completion < 100 AND NOT approved AND norm <> '' ORDER BY poster, norm, posted DESC"); err != nil {
		return err
	}
	uploads = slices.DeleteFunc(uploads, func(pieces []int64) bool { return len(pieces) < 2 })
	if len(uploads) > 0 {
		log.Printf("Joining the pieces of %d uploads", len(uploads))
	}
	for _, pieces := range uploads {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.lookups(func(tx conn) error { return s.readAgain(tx, pieces) }); err != nil {
			return err
		}
	}
	return nil
}

const (
	repackAtOnce = 500
	reuseAfter   = 20 // so many steps at least lie between two VACUUMs, each of which reads all indexes
)

// repack brings the articles of each file into one block. Reading leaves a block per
// batch behind, and earlier versions packed them less tightly. VACUUM in between makes
// room for the next blocks, otherwise the table would grow to twice its size.
func (s *Store) repack(ctx context.Context) error {
	ids, err := s.db.ids("SELECT file_id FROM packs GROUP BY file_id HAVING count(*) > 1 OR bool_or(substring(data FROM 1 FOR 1) <> ?) ORDER BY file_id", []byte{byColumn})
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		log.Printf("Packing the articles of %d files more tightly", len(ids))
	}
	every, steps := max(reuseAfter, len(ids)/repackAtOnce/10), 0
	for some := range slices.Chunk(ids, repackAtOnce) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.lookups(func(tx conn) error { return repack(tx, some) }); err != nil {
			return err
		}
		if steps++; steps%every == 0 {
			if _, err := s.db.exec("VACUUM (TRUNCATE FALSE) packs"); err != nil {
				return err
			}
		}
	}
	return s.lookups(func(conn) error { s.files.clear(); return nil }) // it knows the previous sizes
}

func repack(tx conn, files []int64) error {
	segments, damaged := map[int64][]Segment{}, map[int64][][]byte{}
	if err := tx.each(func(scan func(...any) error) error {
		var id int64
		var data []byte
		if err := scan(&id, &data); err != nil {
			return err
		}
		if part, err := unpack(data); err == nil {
			segments[id] = append(segments[id], part...)
		} else {
			damaged[id] = append(damaged[id], data)
		}
		return nil
	}, "DELETE FROM packs WHERE file_id = ANY(?) RETURNING file_id, data", pq.Array(files)); err != nil {
		return err
	}
	var ids, sizes []int64
	var blocks [][]byte
	add := func(id int64, data []byte) {
		ids, sizes, blocks = append(ids, id), append(sizes, int64(len(data))), append(blocks, data)
	}
	for id, list := range segments {
		add(id, pack(thoroughly, list))
	}
	for id, list := range damaged { // stays as it is
		for _, data := range list {
			add(id, data)
		}
	}
	if _, err := tx.exec("INSERT INTO packs SELECT * FROM unnest(?::bigint[], ?::bytea[])", pq.Array(ids), pq.Array(blocks)); err != nil {
		return err
	}
	_, err := tx.exec("UPDATE files f SET packed = u.size FROM (SELECT id, sum(size)::bigint AS size FROM unnest(?::bigint[], ?::bigint[]) AS n (id, size) GROUP BY id) u WHERE f.id = u.id",
		pq.Array(ids), pq.Array(sizes))
	return err
}
