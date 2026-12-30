package store

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"newzdex/internal/nntp"
	"newzdex/internal/testdb"
)

// BenchmarkIngest stores batches of 10,000 headers: six uploads run at the same
// time, every fourth has a random name.
func BenchmarkIngest(b *testing.B) {
	b.Run("alles", func(b *testing.B) { benchmarkIngest(b) })
	b.Run("auswahl", func(b *testing.B) { benchmarkIngest(b, "nightly -hdtv") }) // matches every fourth
}

func benchmarkIngest(b *testing.B, include ...string) {
	s, err := Open(testdb.Address(b))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	if err := s.AddGroup(GroupChoice{Name: testGroup, BackfillDays: 7}); err != nil {
		b.Fatal(err)
	}
	filter := s.Settings().Filter
	filter.Include = include
	if err := s.SaveFilter(filter); err != nil {
		b.Fatal(err)
	}
	random := rand.New(rand.NewPCG(1, 2))
	type upload struct{ id, files, next int }
	started := 0
	begin := func() *upload { started++; return &upload{started, 5 + random.IntN(35), 0} }
	active := make([]*upload, 6)
	for i := range active {
		active[i] = begin()
	}
	const parts = 70
	number, now := 0, time.Now().Unix()
	batch := func() (list []nntp.Article) {
		for len(list) < 10_000 {
			slot := random.IntN(len(active))
			for range 1 + random.IntN(30) {
				u := active[slot]
				name, title := fmt.Sprintf("linux-build-%d", u.id), ""
				switch u.id % 4 {
				case 0:
					name = fmt.Sprintf("%020x", u.id*7919)
				case 2:
					title = fmt.Sprintf("Nightly Build %d ", u.id)
				}
				number++
				list = append(list, nntp.Article{Number: int64(number), Date: now, Size: 770_000,
					Poster: fmt.Sprintf("poster%d@example.org", u.id%7), MessageID: fmt.Sprintf("%016x%016x@example.org", random.Uint64(), random.Uint64()),
					Subject: fmt.Sprintf(`%s[%02d/%d] - "%s.part%02d.rar" yEnc (%d/%d)`, title, u.next/parts+1, u.files, name, u.next/parts+1, u.next%parts+1, parts)})
				if u.next++; u.next == u.files*parts {
					active[slot] = begin()
				}
			}
		}
		return list
	}
	headers := 0
	for b.Loop() {
		b.StopTimer()
		list := batch()
		b.StartTimer()
		if _, err := s.Ingest(testGroup, Mark{}, list); err != nil {
			b.Fatal(err)
		}
		headers += len(list)
	}
	b.ReportMetric(float64(headers)/b.Elapsed().Seconds(), "header/s")
}
