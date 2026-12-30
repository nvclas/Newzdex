package store

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"newzdex/internal/fakes"
)

// packedByRow is a block as earlier versions wrote it.
func packedByRow(segments []Segment) []byte {
	var raw []byte
	for _, s := range segments {
		raw = binary.AppendUvarint(raw, uint64(s.Number))
		raw = binary.AppendUvarint(raw, uint64(s.Size))
		raw = binary.AppendUvarint(raw, uint64(len(s.MessageID)))
		raw = append(raw, s.MessageID...)
	}
	var out bytes.Buffer
	w, _ := flate.NewWriter(&out, flate.BestSpeed)
	w.Write(raw)
	w.Close()
	return out.Bytes()
}

func TestBlocksOfAllVersions(t *testing.T) {
	var segments []Segment
	for i := range 700 {
		segments = append(segments, Segment{i + 1, fmt.Sprintf("%x@host%d.example", digest(strconv.Itoa(i)), i/400), 790_000 - int64(i%3)})
	}
	for _, list := range [][]Segment{segments, segments[:1], {{5, "no-domain", 0}, {9, "", 1 << 40}, {1 << 30, "a@b@c", 3}}} {
		for name, block := range map[string][]byte{"quickly": pack(quickly, list), "thoroughly": pack(thoroughly, list), "by row": packedByRow(list)} {
			got, err := unpack(block)
			if err != nil || !slices.Equal(got, list) {
				t.Errorf("%s: %v, %d of %d articles", name, err, len(got), len(list))
			}
		}
	}
	if small, large := len(pack(thoroughly, segments)), len(packedByRow(segments)); small*10 > large*9 {
		t.Errorf("%d bytes instead of %d", small, large)
	}
}

func FuzzUnpack(f *testing.F) {
	f.Add(pack(quickly, []Segment{{1, "a@b", 5}, {2, "c@b", 6}}))
	f.Add(packedByRow([]Segment{{1, "a@b", 5}}))
	f.Fuzz(func(_ *testing.T, data []byte) { unpack(data) })
}

func TestStoredFilesArePackedAgain(t *testing.T) {
	s := open(t)
	posts := fakes.Upload("Sintel 2010 1080p", fakes.Volumes("sintel", 3), 50, 0)
	for some := range slices.Chunk(posts, 20) {
		s.add(t, some...)
	}
	articles := func() (all [][]Segment, blocks int, packed bool) {
		r := one(t, s.find(t, Query{}))
		files, err := s.Files(r.ID)
		check(t, err)
		for _, f := range files {
			segments, err := s.Segments(f)
			check(t, err)
			all = append(all, segments)
		}
		check(t, s.db.row("SELECT (SELECT count(*) FROM packs), (SELECT sum(packed) FROM files) = (SELECT sum(length(data)) FROM packs)").Scan(&blocks, &packed))
		return all, blocks, packed
	}
	before, blocks, _ := articles()
	if blocks <= 3 {
		t.Fatalf("%d blocks", blocks)
	}
	// One file comes from an earlier version, another one is damaged
	_, err := s.db.exec("UPDATE packs SET data = ? WHERE ctid = (SELECT min(ctid) FROM packs)", packedByRow(before[0][:1]))
	check(t, err)
	before, _, _ = articles()
	_, err = s.db.exec("INSERT INTO packs SELECT max(id), ? FROM files", []byte{1, 2, 3})
	check(t, err)
	check(t, s.repack(t.Context()))
	_, blocks, exact := blockCount(t, s)
	if blocks != 4 || !exact {
		t.Errorf("%d blocks, sizes right: %v", blocks, exact)
	}
	_, err = s.db.exec("DELETE FROM packs WHERE data = ?", []byte{1, 2, 3})
	check(t, err)
	if after, _, _ := articles(); !slices.EqualFunc(before, after, slices.Equal[[]Segment]) {
		t.Error("the articles have changed")
	}
}

func TestPackingAgainReusesTheSpace(t *testing.T) {
	s := open(t)
	size := func() (bytes int64) {
		check(t, s.db.row("SELECT pg_total_relation_size('packs')").Scan(&bytes))
		return bytes
	}
	_, err := s.db.exec("ALTER TABLE packs DROP CONSTRAINT packs_file_id_fkey") // the files do not matter here
	check(t, err)
	// Damaged blocks keep their size, so that only the way of writing counts
	_, err = s.db.exec("INSERT INTO packs SELECT n % 40000 + 1, ?::bytea || decode(repeat(md5(n::text), 40), 'hex') FROM generate_series(1, 80000) n", []byte{byColumn, 255, 255, 255})
	check(t, err)
	before := size()
	check(t, s.repack(t.Context()))
	if after := size(); after > before*3/2 {
		t.Errorf("grew from %d to %d bytes", before, after)
	}
	var blocks int
	check(t, s.db.row("SELECT count(*) FROM packs").Scan(&blocks))
	if blocks != 80000 {
		t.Errorf("%d blocks", blocks)
	}
}

// blockCount counts the blocks without reading them.
func blockCount(t *testing.T, s *Store) (files, blocks int, exact bool) {
	check(t, s.db.row("SELECT (SELECT count(*) FROM files), (SELECT count(*) FROM packs), (SELECT sum(packed) FROM files) = (SELECT sum(length(data)) FROM packs)").Scan(&files, &blocks, &exact))
	return files, blocks, exact
}
