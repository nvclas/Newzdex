package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"newzdex/internal/fakes"
)

var debian = append(fakes.Volumes("debian-12", 2), "debian-12.vol0+1.par2")

func one(t *testing.T, list []Release) Release {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("%d releases instead of one: %q", len(list), names(list))
	}
	return list[0]
}

func TestFilesBecomeOneRelease(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 0)...)
	r := one(t, s.find(t, Query{}))
	if r.Name != "debian-12" || r.Files != 3 || r.Completion != 100 || r.Size != 9*750_000 {
		t.Errorf("%+v", r)
	}
}

func TestPartsMaySpreadOverManyScans(t *testing.T) {
	s := open(t)
	for _, post := range fakes.Upload("", debian, 3, 0) {
		s.add(t, post)
		s.forgetFiles() // as after a restart
	}
	if r := one(t, s.find(t, Query{})); r.Completion != 100 {
		t.Errorf("%+v", r)
	}
}

func TestReadingTwiceChangesNothing(t *testing.T) {
	s := open(t)
	posts := fakes.Upload("", debian, 3, 0)
	s.add(t, posts...)
	s.forgetFiles()
	s.add(t, posts...)
	if r := one(t, s.find(t, Query{})); r.Size != 9*750_000 {
		t.Errorf("%+v", r)
	}
}

func TestIncompleteUploadsAreHiddenWithReason(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 0)[:6]...) // the third file is missing entirely
	if list := s.find(t, Query{}); len(list) != 0 {
		t.Errorf("visible: %q", names(list))
	}
	r := one(t, s.find(t, Query{Junk: true}))
	if !slices.Equal(reasonNames(r), []string{"incomplete"}) || r.Completion != 66.66 {
		t.Errorf("%+v", r)
	}
}

func TestInterleavedUploadsStaySeparate(t *testing.T) {
	for _, title := range []string{"", "New ISO"} {
		s := open(t)
		a := fakes.Upload(title, fakes.Volumes("linux-aaa", 3), 3, 0)
		b := fakes.Upload(title, fakes.Volumes("linux-bbb", 3), 3, 0)
		for i := range a {
			s.add(t, a[i], b[i])
		}
		list := s.find(t, Query{})
		if len(list) != 2 {
			t.Fatalf("title %q: %d releases", title, len(list))
		}
		for _, r := range list {
			files, err := s.Files(r.ID)
			check(t, err)
			for _, f := range files {
				if f.Name[:9] != files[0].Name[:9] {
					t.Errorf("title %q: %s and %s mixed up", title, f.Name, files[0].Name)
				}
			}
		}
	}
}

func TestAlbumIsGroupedByTitle(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Künstler - Album", []string{"01 - A.mp3", "02 - B.mp3", "album.par2"}, 2, 0)...)
	if r := one(t, s.find(t, Query{})); r.Name != "Künstler - Album" || r.Files != 3 || r.Category != 3010 {
		t.Errorf("%+v", r)
	}
}

func TestSameNameMuchLaterIsNewRelease(t *testing.T) {
	s := open(t)
	old := fakes.Upload("", debian, 3, 40*24*time.Hour)
	for i := range old {
		old[i].MessageID = "alt-" + old[i].Subject
	}
	s.add(t, old...)
	s.add(t, fakes.Upload("", debian, 3, 0)...)
	if list := s.find(t, Query{}); len(list) != 2 || list[0].Completion != 100 || list[1].Completion != 100 {
		t.Errorf("%+v", list)
	}
}

func TestCrosspostsAreOneReleaseInTwoGroups(t *testing.T) {
	s := open(t)
	check(t, s.AddGroup(GroupChoice{Name: "alt.binaries.linux"}))
	posts := fakes.Upload("", debian, 3, 0)
	s.add(t, posts...)
	s.addTo(t, "alt.binaries.linux", posts...)
	r := one(t, s.find(t, Query{Group: "alt.binaries.linux"}))
	if !slices.Equal(r.Groups, []string{"alt.binaries.linux", testGroup}) {
		t.Errorf("%q", r.Groups)
	}
}

func TestUnreadableNamesAreDropped(t *testing.T) {
	s := open(t)
	s.change(t, func(f *Filter) { f.Resolve = false })
	random := fakes.Upload("", fakes.Volumes("a8f3c0d19e77b2aa4410", 2), 3, 0)
	if dropped := s.add(t, random...); dropped != 6 {
		t.Errorf("%d dropped", dropped)
	}
	filter := s.Settings().Filter
	filter.Unreadable = false
	check(t, s.SaveFilter(filter))
	s.forgetFiles()
	s.add(t, random...)
	one(t, s.find(t, Query{}))
	filter.Unreadable = true // also affects what is stored already
	check(t, s.SaveFilter(filter))
	if r := one(t, s.find(t, Query{Junk: true})); !slices.Equal(reasonNames(r), []string{"obfuscated"}) {
		t.Errorf("%q", r.Junk)
	}
}

func TestReadableTitleSavesRandomFilenames(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Fedora 40 Live", fakes.Volumes("a8f3c0d19e77b2aa4410", 2), 3, 0)...)
	if r := one(t, s.find(t, Query{})); r.Name != "Fedora 40 Live" {
		t.Error(r.Name)
	}
}

func TestExcludedSubjects(t *testing.T) {
	s := open(t)
	filter := s.Settings().Filter
	filter.Exclude = []string{`\bspam\b`, " "}
	check(t, s.SaveFilter(filter))
	if dropped := s.add(t, fakes.Upload("SPAM", debian, 1, 0)...); dropped != 3 {
		t.Errorf("%d dropped", dropped)
	}
	filter.Exclude = []string{"("}
	if err := s.SaveFilter(filter); err == nil {
		t.Error("invalid pattern accepted")
	}
}

// Every file has one bit per part. Posts with absurd part numbers could use up all
// the memory that way.
func TestAbsurdPartNumbersDoNotEatMemory(t *testing.T) {
	s := open(t)
	posts := fakes.Upload("", debian, 3, 0)
	for i := range 2000 {
		posts = append(posts, fakes.Post{Subject: fmt.Sprintf(`"film-%d.mkv" yEnc (999999/999999)`, i)})
	}
	dropped, kept := s.add(t, posts...), 0
	for _, refs := range s.files.refs {
		for _, ref := range refs {
			kept += len(ref.have)
		}
	}
	if kept > growthLimit || kept > s.files.bytes || dropped == 0 {
		t.Errorf("%d bytes kept, %d counted, %d dropped", kept, s.files.bytes, dropped)
	}
	if got := s.find(t, Query{Text: "debian"}); len(got) != 1 {
		t.Errorf("%d real releases", len(got))
	}
	s.forgetFiles()
	if dropped := s.add(t, fakes.Post{Subject: `"remux.mkv" yEnc (150000/150000)`, Poster: "b@example.org"}); dropped != 0 { // about 100 GB in one piece really does exist
		t.Error("very large file dropped")
	}
}

func TestPurge(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 10*24*time.Hour)[1:]...)
	s.add(t, fakes.Upload("", []string{"ubuntu-24.rar"}, 3, 0)...)
	purge := func(want int64) {
		t.Helper()
		if removed, err := s.Purge(); err != nil || removed != want {
			t.Fatalf("%d removed instead of %d (%v)", removed, want, err)
		}
	}
	purge(0) // still fresh, may get completed
	_, err := s.db.exec("UPDATE releases SET updated = updated - 5 * 86400")
	check(t, err)
	edge := time.Now().Add(-10 * 24 * time.Hour).Unix()
	check(t, s.SetCursor(Group{Name: testGroup, Low: 100, High: 200, LowDate: edge}))
	purge(0) // at the edge of the backfill, older parts are still to come
	check(t, s.SetCursor(Group{Name: testGroup, Low: 100, High: 200, LowDate: edge, Exhausted: true}))
	purge(1)
	if got := names(s.find(t, Query{})); !slices.Equal(got, []string{"ubuntu-24"}) {
		t.Errorf("%q", got)
	}
	var files, packs int
	check(t, s.db.row("SELECT (SELECT count(*) FROM files), (SELECT count(*) FROM packs)").Scan(&files, &packs))
	if files != 1 || packs != 1 {
		t.Errorf("%d files and %d article lists left", files, packs)
	}
}

func TestNewServerResetsCursors(t *testing.T) {
	s := open(t)
	check(t, s.SetCursor(Group{Name: testGroup, Low: 1, High: 9}))
	provider := s.Settings().Provider
	provider.Host = "news.example.org"
	check(t, s.SaveProvider(provider))
	groups, err := s.Groups()
	check(t, err)
	if groups[0].High != 0 {
		t.Errorf("%+v", groups[0])
	}
}

// If the scan starts in the middle of an upload, its first places in the file
// counter are still free. The next upload must not take them.
func TestLaterUploadDoesNotFillGapsOfAnEarlierOne(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", fakes.Volumes("linux-aaa", 4), 2, 0)[4:]...)
	s.add(t, fakes.Upload("", fakes.Volumes("linux-bbb", 4), 2, 0)...)
	if r := one(t, s.find(t, Query{})); r.Name != "linux-bbb" || r.Files != 4 {
		t.Errorf("%+v", r)
	}
}
