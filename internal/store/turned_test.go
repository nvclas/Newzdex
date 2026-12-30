package store

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"newzdex/internal/fakes"
)

// mixedUp is an upload with the counters the wrong way round.
func mixedUp(name string, volumes, parts int, subject string) (posts []fakes.Post) {
	for volume := 1; volume <= volumes; volume++ {
		file := fmt.Sprintf("%s.part%02d.rar", name, volume)
		for part := 1; part <= parts; part++ {
			posts = append(posts, fakes.Post{Poster: "Reupload <a@example.org>", Subject: mixedSubject(subject, file, part, parts, volume, volumes)})
		}
	}
	return posts
}

func mixedSubject(format, file string, part, parts, volume, volumes int) string {
	hash := digest(file, strconv.Itoa(part))
	return strings.TrimSuffix(fmt.Sprintf(format+"%.0[6]s", file, part, parts, volume, volumes, hex.EncodeToString(hash)), " ")
}

const hashed = `%[1]s [%[2]d/%[3]d] - "%[6]s" yEnc (%[4]d/%[5]d)` // another name in quotes for every article
const titled = `"Der.lange.Weg.2010.German.DL.2160p.UHD.BluRay.x265-DEMO" - %[1]s [%[2]d/%[3]d] (%[4]d/%[5]d)`
const swapped = `%[1]s [%[2]d/%[3]d] - "%[1]s" yEnc (%[4]d/%[5]d)`

func TestMixedUpCountersAreTurned(t *testing.T) {
	const name = "der.lange.weg.2010.german.dl.2160p.uhd.bluray.x265-demo"
	for _, subject := range []string{swapped, hashed, titled, `[%[2]d/%[3]d] - "%[1]s" yEnc (%[4]d/%[5]d)`, `%[1]s [%[2]d/%[3]d] yEnc (%[4]d/%[5]d)`, `"%[1]s" - (%[2]d/%[3]d) - yEnc - (%[4]d/%[5]d)`} {
		s := open(t)
		posts := mixedUp(name, 12, 30, subject)
		slices.Reverse(posts)
		for some := range slices.Chunk(posts, 77) { // the batches end anywhere, even after one or two articles of a file
			s.add(t, some...)
		}
		r := one(t, s.find(t, Query{}))
		if !strings.EqualFold(r.Name, name) || (subject == titled) != (r.Name != name) || r.Completion != 100 || r.Files != 12 || r.FilesTotal != 12 || r.Attributes.Resolution != "2160p" {
			t.Errorf("%s: %+v", subject, r)
		}
		files, err := s.Files(r.ID)
		check(t, err)
		for i, f := range files {
			segments, err := s.Segments(f)
			check(t, err)
			if len(segments) != 30 || f.PartsTotal != 30 || f.Number != i+1 || segments[6].Number != 7 || segments[6].MessageID != mixedSubject(subject, f.Name, 7, 30, i+1, 12) {
				t.Errorf("%+v, %d articles", f, len(segments))
			}
		}
	}
}

// A normal upload must never be turned, whatever the order and the size of the batches.
func TestProperCountersStay(t *testing.T) {
	for _, chunk := range []int{1, 2, 3, 40, 5000} {
		s := open(t)
		posts := fakes.Upload("Der Weg 2010 German 1080p", fakes.Volumes("der.weg", 20), 20, 0)
		for number := range 5 { // the same file name in several places
			for part := range 4 {
				posts = append(posts, fakes.Post{Subject: fmt.Sprintf(`Album [%d/5] - "track.mp3" yEnc (%d/4)`, number+1, part+1)})
			}
		}
		rand.New(rand.NewPCG(1, 2)).Shuffle(len(posts), func(i, j int) { posts[i], posts[j] = posts[j], posts[i] })
		for some := range slices.Chunk(posts, chunk) {
			s.add(t, some...)
		}
		found := s.find(t, Query{Sort: "name"})
		if len(found) != 2 {
			t.Fatalf("batches of %d: %q", chunk, names(found))
		}
		for _, r := range found {
			if r.Completion != 100 || r.Files != r.FilesTotal {
				t.Errorf("batches of %d: %s has %d of %d files, %v %%", chunk, r.Name, r.Files, r.FilesTotal, r.Completion)
			}
		}
	}
}

// randomUpload is one whose files only have random names, posted by somebody who mixes
// up the counters. The name in quotes holds the files together.
func randomUpload(title string, volumes, parts int) (posts []fakes.Post) {
	for volume := 1; volume <= volumes; volume++ {
		file := hex.EncodeToString(digest(title, strconv.Itoa(volume))[:8])
		for part := 1; part <= parts; part++ {
			subject := fmt.Sprintf(`"%s" - %s.rar [%d/%d] (%d/%d)`, title, file, part, parts, volume, volumes)
			if volumes == 1 {
				subject = fmt.Sprintf(`"%s" - %s.rar [%d/%d] `, title, file, part, parts)
			}
			posts = append(posts, fakes.Post{Poster: "Reupload <a@example.org>", Subject: subject})
		}
	}
	return posts
}

func TestMixedUpCountersOfRandomNames(t *testing.T) {
	proper := fakes.Upload("Der Weg 2010 German 1080p", fakes.Volumes("der.weg", 6), 45, 0)
	for i := range proper { // the same poster also gets it right
		proper[i].Poster = "Reupload <a@example.org>"
	}
	for _, volumes := range []int{1, 7} {
		posts := append(randomUpload("7ff928ba4019534c", volumes, 90), proper...)
		compare := func(s *Store, way string) {
			t.Helper()
			found := append(s.find(t, Query{}), s.find(t, Query{Junk: true})...) // random names wait for the check
			if len(found) != 2 {
				t.Fatalf("%s, %d volumes: %q", way, volumes, names(found))
			}
			for _, r := range found {
				if r.Completion != 100 || r.Files != volumes && r.Files != 6 {
					t.Errorf("%s, %d volumes: %s has %d of %d files, %v %%", way, volumes, r.Name, r.Files, r.FilesTotal, r.Completion)
				}
			}
		}
		s := open(t)
		for some := range slices.Chunk(posts, 77) {
			s.add(t, some...)
		}
		compare(s, "at once")

		s = open(t)
		for some := range slices.Chunk(posts, 5) { // too few at a time to notice
			clear(s.files.mixed)
			s.add(t, some...)
		}
		_, err := s.db.exec(saveRules, strconv.Itoa(rules-1))
		if err == nil {
			err = s.Recalculate(t.Context(), func(_, _ int64) {})
		}
		if err != nil {
			t.Fatal(err)
		}
		compare(s, "afterwards")
	}
}

// Without the search for real names, random ones are not stored, mixed up or not.
func TestMixedUpRandomNamesAreNotStored(t *testing.T) {
	s := open(t)
	stored := func() []Release { return append(s.find(t, Query{}), s.find(t, Query{Junk: true})...) }
	resolve := func(on bool) {
		filter := s.Settings().Filter
		filter.Resolve, filter.Include = on, []string{"german 1080p"}
		check(t, s.SaveFilter(filter))
	}
	posts := randomUpload("7ff928ba4019534c", 3, 90)
	resolve(false)
	for some := range slices.Chunk(posts, 7) {
		s.add(t, some...)
	}
	if found := stored(); len(found) != 0 {
		t.Errorf("%q", names(found))
	}
	// What is there already must survive an update, whatever the settings are by now
	resolve(true)
	for some := range slices.Chunk(posts, 7) {
		clear(s.files.mixed)
		s.add(t, some...)
	}
	resolve(false)
	_, err := s.db.exec(saveRules, strconv.Itoa(rules-1))
	check(t, err)
	check(t, s.Recalculate(t.Context(), func(_, _ int64) {}))
	if found := stored(); len(found) != 1 || found[0].Completion != 100 || found[0].Files != 3 {
		t.Errorf("%+v", found)
	}
}

// What the previous version has torn apart is put together after the update.
func TestTornReleasesAreRepaired(t *testing.T) {
	for _, subject := range []string{hashed, titled} {
		s := open(t)
		files := func() (n int) {
			check(t, s.db.row("SELECT count(*) FROM files").Scan(&n))
			return n
		}
		const name = "der.lange.weg.2010.german.dl.2160p.uhd.bluray.x265-demo"
		for _, post := range mixedUp(name, 8, 40, subject) { // one at a time nobody notices
			clear(s.files.mixed)
			s.add(t, post)
		}
		s.add(t, fakes.Upload("Sintel 2010 1080p", fakes.Volumes("sintel", 3), 50, 0)...)
		if n := files(); n != 8*40+3 {
			t.Fatalf("%d files", n)
		}
		_, err := s.db.exec(saveRules, strconv.Itoa(rules-1))
		check(t, err)
		check(t, s.Recalculate(t.Context(), func(_, _ int64) {}))
		r := one(t, s.find(t, Query{Text: "2160p"}))
		if !strings.EqualFold(r.Name, name) || r.Completion != 100 || r.Files != 8 {
			t.Errorf("%+v", r)
		}
		if n := files(); n != 8+3 || len(s.find(t, Query{})) != 2 {
			t.Errorf("%d files", n)
		}
	}
}
