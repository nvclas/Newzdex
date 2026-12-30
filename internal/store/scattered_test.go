package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"newzdex/internal/fakes"
)

const scatteredName = "Der.lange.Weg.2010.German.DL.1080p.BluRay.x264-DEMO"

// scattered spreads the articles of an upload over many days.
func scattered(title string, files []string, parts, days int, tag string) []fakes.Post {
	posts := fakes.Upload(title, files, parts, 0)
	random := rand.New(rand.NewPCG(7, 7))
	for i := range posts {
		posts[i].Age = time.Duration(random.IntN(days*24)) * time.Hour
		posts[i].MessageID = tag + strconv.Itoa(i)
	}
	slices.SortFunc(posts, func(a, b fakes.Post) int { return int(a.Age - b.Age) }) // the newest first, as the backfill does
	return posts
}

func (s *Store) addInBatches(t *testing.T, posts []fakes.Post) {
	for some := range slices.Chunk(posts, 50) {
		s.add(t, some...)
	}
}

func TestScatteredUploadIsOneRelease(t *testing.T) {
	for name, files := range map[string][]string{
		"named volumes": fakes.Volumes("weg-1080p", 10), "single files": {"weg.mkv", "weg.nfo.txt"}, "numbered volumes": fakes.Volumes("ich22877", 10),
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			posts := scattered(scatteredName, files, 60, 200, "a")
			s.addInBatches(t, posts)
			r := one(t, s.find(t, Query{}))
			if r.Completion != 100 || r.Files != len(files) {
				t.Errorf("%d of %d files, %v %%", r.Files, len(files), r.Completion)
			}
			list, err := s.Files(r.ID)
			check(t, err)
			for _, f := range list {
				segments, err := s.Segments(f)
				check(t, err)
				for i, segment := range segments {
					if segment.Number != i+1 {
						t.Fatalf("%s: article %d in place %d", f.Name, segment.Number, i+1)
					}
				}
			}
		})
	}
}

// The same upload once more is a release of its own, and so is everything whose name
// does not say much.
func TestCompleteRepostsStayApart(t *testing.T) {
	for _, title := range []string{scatteredName, "Urlaub"} {
		s := open(t)
		for i, age := range []time.Duration{0, 30, 60} {
			posts := fakes.Upload(title, fakes.Volumes("ich22877", 5), 60, age*24*time.Hour)
			for j := range posts {
				posts[j].MessageID = fmt.Sprintf("%d-%d", i, j)
			}
			s.addInBatches(t, posts)
		}
		list := s.find(t, Query{})
		if len(list) != 3 {
			t.Fatalf("%s: %d releases", title, len(list))
		}
		for _, r := range list {
			if r.Completion != 100 || r.Files != 5 {
				t.Errorf("%s: %d files, %v %%", title, r.Files, r.Completion)
			}
		}
	}
}

// Episodes may share title and counter, only the archives tell them apart.
func TestEpisodesWithTheSameTitleStayApart(t *testing.T) {
	s := open(t)
	for week := range 4 {
		posts := fakes.Upload("Serie.S01.German.DL.720p.WEB.x264-DEMO", fakes.Volumes(fmt.Sprintf("serie-s01e%02d", week+1), 8), 30, time.Duration(week)*7*24*time.Hour)
		posts = slices.Delete(posts, 60+week*30, 90+week*30) // one volume is missing, a different one each time
		s.addInBatches(t, posts)
	}
	list := append(s.find(t, Query{}), s.find(t, Query{Junk: true})...)
	if len(list) != 4 {
		t.Errorf("%d releases", len(list))
	}
	for _, r := range list {
		if r.Files != 7 {
			t.Errorf("%d files", r.Files)
		}
	}
}

// Articles that are there twice must not spoil the first copy.
func TestSecondCopyOfPiecesGoesElsewhere(t *testing.T) {
	s := open(t)
	files := fakes.Volumes("ich22877", 6)
	again := scattered(scatteredName, files, 40, 200, "b")
	random := rand.New(rand.NewPCG(3, 3))
	random.Shuffle(len(again), func(i, j int) { again[i], again[j] = again[j], again[i] })
	posts := append(scattered(scatteredName, files, 40, 200, "a"), again[:80]...)
	slices.SortStableFunc(posts, func(a, b fakes.Post) int { return int(a.Age - b.Age) })
	s.addInBatches(t, posts)
	r := one(t, slices.DeleteFunc(s.find(t, Query{}), func(r Release) bool { return r.Completion < 100 }))
	if r.Files != 6 {
		t.Errorf("%d files", r.Files)
	}
}

func TestScatteredPiecesAreJoinedAfterTheUpdate(t *testing.T) {
	s := open(t)
	posts := scattered(scatteredName, fakes.Volumes("ich22877", 10), 60, 200, "a")
	for i := range posts {
		posts[i].Poster = fmt.Sprintf("%d@example.org", posts[i].Age/(20*24*time.Hour)) // so that they do not find each other yet
	}
	s.addInBatches(t, posts)
	_, err := s.db.exec("UPDATE releases SET poster = 'ich@example.org'")
	check(t, err)
	if pieces := len(append(s.find(t, Query{}), s.find(t, Query{Junk: true})...)); pieces != 10 {
		t.Fatalf("%d pieces", pieces)
	}
	_, err = s.db.exec(saveRules, strconv.Itoa(rules-1))
	check(t, err)
	check(t, s.Recalculate(t.Context(), func(_, _ int64) {}))
	if r := one(t, s.find(t, Query{})); r.Completion != 100 || r.Files != 10 {
		t.Errorf("%d files, %v %%", r.Files, r.Completion)
	}
}
