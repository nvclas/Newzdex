package store

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"newzdex/internal/nntp"
)

// fill reads in one day with count releases of 1000 articles each.
func (s *Store) fill(t *testing.T, daysAgo, count int, complete bool) {
	t.Helper()
	for i := range count {
		name := fmt.Sprintf("debian-build-%d-%x", daysAgo, i*7919+rand.IntN(7919))
		var list []nntp.Article
		for n := range 1000 {
			if complete || n%2 == 0 {
				list = append(list, nntp.Article{Subject: fmt.Sprintf(`"%s.iso" yEnc (%d/1000)`, name, n+1), Poster: "a@example.org", Size: 750_000,
					Date: time.Now().Unix() - int64(daysAgo)*day, MessageID: fmt.Sprintf("%016x%016x@example.org", rand.Uint64(), rand.Uint64())})
			}
		}
		_, err := s.Ingest(testGroup, Mark{}, list)
		check(t, err)
	}
}

func (s *Store) setLimit(t *testing.T, megabytes float64) {
	t.Helper()
	general := s.Settings().General
	general.MaxIndexGB = megabytes / 1000
	check(t, s.save("general", general)) // SaveGeneral requires at least 1 GB
}

func TestIndexStaysWithinItsLimit(t *testing.T) {
	s := open(t)
	check(t, s.SetCursor(Group{Name: testGroup, Low: 1, High: 9, LowDate: time.Now().Unix() - 9*day}))
	s.fill(t, 5, 100, false) // incomplete, sacrificed first
	_, err := s.db.exec("UPDATE releases SET updated = updated - 5 * 86400")
	check(t, err)
	for days := 4; days >= 1; days-- {
		s.fill(t, days, 150, true)
	}
	before, err := s.databaseSize()
	check(t, err)
	if full, err := s.Full(); err != nil || full {
		t.Errorf("full already with 50 GB: %v %v", full, err)
	}
	limit := float64(before) * 0.85 / 1e6
	s.setLimit(t, limit)
	if full, err := s.Full(); err != nil || !full {
		t.Errorf("not full: %v %v", full, err)
	}
	removed, err := s.Shrink(t.Context())
	check(t, err)
	if used, err := s.used(); err != nil || float64(used) > limit*1e6 {
		t.Errorf("%d of %.0f bytes in use (%v)", used, limit*1e6, err)
	}
	byDay := map[int64]int{}
	list := append(s.find(t, Query{Limit: 1000}), s.find(t, Query{Limit: 1000, Junk: true})...)
	for _, r := range list {
		byDay[(time.Now().Unix()-r.Posted)/day]++
	}
	t.Logf("%.1f MB, limit %.1f MB, %d deleted, left per day: %v", float64(before)/1e6, limit, removed, byDay)
	if byDay[1] != 150 || byDay[2] != 150 || byDay[5] != 0 || byDay[4] == 150 {
		t.Errorf("wrong order: %v", byDay)
	}
	groups, err := s.Groups()
	check(t, err)
	if !groups[0].Evicted || groups[0].NeedsBackfill(0) {
		t.Errorf("backfill would fetch deleted posts again: %+v", groups[0])
	}

	for range 4 { // freed space is used again, the files do not keep growing
		s.fill(t, 0, 100, true)
		_, err = s.Shrink(t.Context())
		check(t, err)
	}
	after, err := s.databaseSize()
	check(t, err)
	t.Logf("%.1f MB after 400 more releases", float64(after)/1e6)
	if float64(after) > 1.2*limit*1e6 {
		t.Errorf("grown to %d bytes", after)
	}

	general := s.Settings().General
	general.MaxIndexGB = 10
	check(t, s.SaveGeneral(general)) // there is room again, so the backfill reads once more
	groups, err = s.Groups()
	check(t, err)
	if g := groups[0]; g.Evicted || g.Low != g.High+1 {
		t.Errorf("%+v", g)
	}
}

func TestLoweringTheLimitGivesSpaceBack(t *testing.T) {
	s := open(t)
	s.fill(t, 2, 400, true)
	before, err := s.databaseSize()
	check(t, err)
	s.setLimit(t, float64(before)*0.6/1e6)
	_, err = s.Shrink(t.Context())
	check(t, err)
	if after, err := s.databaseSize(); err != nil || after > before*7/10 {
		t.Errorf("%d of %d bytes left (%v)", after, before, err)
	}
	r := s.find(t, Query{Limit: 1})[0]
	files, err := s.Files(r.ID)
	check(t, err)
	if segments, err := s.Segments(files[0]); err != nil || len(segments) != 1000 {
		t.Errorf("%d articles (%v)", len(segments), err)
	}
}

func TestDeadRowsAreNoReasonToDelete(t *testing.T) {
	s := open(t)
	s.fill(t, 2, 300, true)
	check(t, s.vacuum("VACUUM (TRUNCATE FALSE)"))
	before, err := s.used()
	check(t, err)
	for range 2 {
		_, err := s.db.exec("UPDATE packs SET data = data || ''::bytea")
		check(t, err)
	}
	s.setLimit(t, float64(before)*1.15/1e6)
	if used, err := s.used(); err != nil || float64(used) < float64(before)*1.15 {
		t.Fatalf("%d bytes, now %d: too few dead rows for this test (%v)", before, used, err)
	}
	if removed, err := s.Shrink(t.Context()); err != nil || removed != 0 {
		t.Errorf("%d releases deleted, %v", removed, err)
	}
}

func TestNothingGoesWhileRulesAreApplied(t *testing.T) {
	s := open(t)
	s.fill(t, 2, 300, true)
	_, err := s.db.exec("INSERT INTO settings VALUES ('rules', '0') ON CONFLICT (name) DO UPDATE SET value = excluded.value")
	check(t, err)
	size, err := s.databaseSize()
	check(t, err)
	s.setLimit(t, float64(size)*0.8/1e6)
	asked := false
	check(t, s.Recalculate(t.Context(), func(_, _ int64) {
		asked = true
		if removed, err := s.Shrink(t.Context()); err != nil || removed != 0 {
			t.Errorf("%d releases deleted, %v", removed, err)
		}
	}))
	if !asked {
		t.Error("the rules were not applied")
	}
	if removed, err := s.Shrink(t.Context()); err != nil || removed == 0 {
		t.Errorf("afterwards %d deleted, %v", removed, err)
	}
}

func TestWithoutMeasuringReadingStops(t *testing.T) {
	s := open(t)
	s.fill(t, 1, 5, true)
	s.measures = false
	s.setLimit(t, 5)
	if _, err := s.Shrink(t.Context()); err != ErrFull {
		t.Error(err)
	}
	s.setLimit(t, 0)
	if removed, err := s.Shrink(t.Context()); err != nil || removed != 0 {
		t.Errorf("unlimited, still %d deleted, %v", removed, err)
	}
}
