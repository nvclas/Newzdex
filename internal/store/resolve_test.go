package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"newzdex/internal/archive"
	"newzdex/internal/fakes"
	"newzdex/internal/media"
	"newzdex/internal/parse"
)

const realName = "Sintel.2010.German.1080p.WEB-DL.H.264-DEMO"

var hiddenNames = []string{"a8f3c0d19e77b2aa4410", "b91e44d07c3f5a6681d2", "c07d5512fe98ab34e6a1", "d5e6f7a8b9c0d1e2f3a4"}

func TestRandomNamesWaitForTheirRealName(t *testing.T) {
	s := open(t)
	if dropped := s.add(t, fakes.Upload("", fakes.Volumes(hiddenNames[0], 2), 400, 0)...); dropped != 0 {
		t.Fatalf("%d dropped", dropped)
	}
	if r := one(t, s.find(t, Query{Junk: true})); !slices.Equal(reasonNames(r), []string{"obfuscated"}) {
		t.Errorf("%+v", r.Junk)
	}
	waiting, err := s.Unchecked(10)
	check(t, err)
	r := one(t, waiting)
	check(t, s.SaveCheck(r.ID, CheckResult{Resolved: parse.Candidate{Name: realName, Source: "par2"}}, parse.Password))
	r = one(t, s.find(t, Query{Text: "sintel german"}))
	if r.Name != realName || r.ResolvedFrom != "par2" || r.Category != 2040 || r.Attributes.Group != "DEMO" || !slices.Equal(r.Attributes.Languages, []string{"de"}) {
		t.Errorf("%+v", r)
	}
	one(t, s.find(t, Query{Text: hiddenNames[0]})) // the NZB has the old name, so it can still be found by it
	stats, err := s.Stats()
	check(t, err)
	if stats.Resolved != 1 {
		t.Errorf("%+v", stats)
	}
}

func TestCounterJoinsFilesWithDifferentRandomNames(t *testing.T) {
	s := open(t)
	var files []string
	for i, name := range hiddenNames {
		files = append(files, name+[]string{".rar", ".r00", ".r01", ".par2"}[i])
	}
	a, b := fakes.Upload("", files, 2, 0), fakes.Upload("", fakes.Volumes("e1d2c3b4a5f60718293a", 4), 2, 0)
	for i := range a { // another upload of the same poster runs at the same time
		s.add(t, a[i], b[i])
	}
	list := s.find(t, Query{Junk: true})
	if len(list) != 2 || list[0].Files != 4 || list[1].Files != 4 {
		t.Errorf("%+v", list)
	}
}

// Without a counter every file starts as a release of its own. The order in which
// they are checked must not matter.
func TestPAR2JoinsScatteredFiles(t *testing.T) {
	protected := []archive.Protected{}
	for i, name := range fakes.Volumes(realName, 3) {
		protected = append(protected, archive.Protected{Name: name, Size: 3e8, Fingerprint: string(rune('x' + i))})
	}
	for _, order := range [][]int{{0, 1, 2, 3, 4}, {3, 0, 1, 4, 2}, {4, 3, 2, 1, 0}} {
		s := open(t)
		var posts []fakes.Post
		for _, name := range append(slices.Clone(hiddenNames), "f00dfeed1234567890ab") {
			for _, post := range fakes.Upload("", []string{name}, 400, 0) {
				post.Subject = strings.Replace(post.Subject, "[1/1] - ", "", 1)
				posts = append(posts, post)
			}
		}
		s.add(t, posts...)
		waiting, err := s.Unchecked(10)
		check(t, err)
		if len(waiting) != 5 {
			t.Fatalf("%d waiting", len(waiting))
		}
		byName := map[string]Release{}
		for _, r := range waiting {
			byName[r.Name] = r
		}
		for _, i := range order {
			result := CheckResult{}
			switch {
			case i < 3:
				result.Fingerprint = protected[i].Fingerprint
			case i == 3:
				result.Protected, result.Suffix, result.Resolved = protected, ".par2", parse.Candidate{Name: realName, Source: "par2"}
			case i == 4:
				result.Protected, result.Suffix, result.Resolved = protected, ".vol0+1.par2", parse.Candidate{Name: realName, Source: "par2"}
			}
			name := "f00dfeed1234567890ab"
			if i < 4 {
				name = hiddenNames[i]
			}
			check(t, s.SaveCheck(byName[name].ID, result, 0))
		}
		r := one(t, s.find(t, Query{}))
		if r.Name != realName || r.Files != 5 || r.Completion != 100 || r.Checked != 0 {
			t.Errorf("order %v: %+v", order, r)
		}
		files, err := s.Files(r.ID)
		check(t, err)
		if files[0].Name != realName+".part1.rar" || !strings.Contains(files[0].subject, hiddenNames[0]) {
			t.Errorf("%+v", files[0])
		}
		// latecomers find their file even after it was moved
		s.add(t, posts[0])
		if list := append(s.find(t, Query{}), s.find(t, Query{Junk: true})...); len(list) != 1 {
			t.Errorf("%q", names(list))
		}
	}
}

func TestSameContentUnderAnotherName(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", fakes.Volumes("debian-12", 2), 3, 48*time.Hour)...)
	s.add(t, fakes.Upload("", fakes.Volumes("ganz-anderer-name", 2), 5, 0)...)
	for _, r := range s.find(t, Query{}) {
		check(t, s.SaveCheck(r.ID, CheckResult{Fingerprint: "abc:1"}, 0))
	}
	check(t, s.MarkDuplicates())
	if r := one(t, s.find(t, Query{})); r.Name != "debian-12" {
		t.Error(r.Name)
	}
	r := one(t, s.find(t, Query{Junk: true}))
	others, err := s.Alternatives(r)
	check(t, err)
	if !slices.Equal(reasonNames(r), []string{"duplicate"}) || one(t, others).Name != "debian-12" {
		t.Errorf("%+v %q", r.Junk, names(others))
	}
}

func TestGapsNeedRepairData(t *testing.T) {
	s := open(t)
	s.change(t, func(f *Filter) { f.MinCompletion = 50 })
	s.add(t, fakes.Upload("", fakes.Volumes("debian-12", 2), 10, 0)[1:]...)
	r := one(t, s.find(t, Query{Junk: true}))
	if !slices.Equal(reasonNames(r), []string{"irreparable"}) || r.Junk[0].Detail.String() != "1 part is missing, there is no repair data" {
		t.Errorf("%+v", r.Junk)
	}
	s.add(t, fakes.Upload("", []string{"ubuntu-24.rar", "ubuntu-24.vol0+2.par2"}, 10, 0)[3:]...)
	if r := one(t, s.find(t, Query{})); r.Name != "ubuntu-24" {
		t.Errorf("repairable but hidden: %+v", r)
	}
	s.change(t, func(f *Filter) { f.Irreparable = false })
	if list := s.find(t, Query{}); len(list) != 2 {
		t.Errorf("%q", names(list))
	}
}

func TestPAR2RevealsMissingFiles(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", []string{"debian-12.part1.rar", "debian-12.par2"}, 5, 0)...)
	r := one(t, s.find(t, Query{}))
	check(t, s.SaveCheck(r.ID, CheckResult{Protected: []archive.Protected{{Name: "debian-12.part1.rar"}, {Name: "debian-12.part2.rar"}, {Name: "debian.nfo"}}}, 0))
	if r := one(t, s.find(t, Query{Junk: true})); r.Completion != 66.66 || r.FilesTotal != 2 {
		t.Errorf("%+v", r)
	}
}

func TestContentCorrectsTheName(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Sintel 2010 2160p", fakes.Volumes("sintel", 4), 400, 0)...)
	r := one(t, s.find(t, Query{}))
	small := &media.Info{Seconds: 888, Width: 1280, Height: 544, Codec: "H.264", Audio: []media.Track{{Codec: "AC-3", Channels: 6, Language: "ger"}, {Codec: "AAC", Channels: 2, Language: "eng"}}}
	check(t, s.SaveCheck(r.ID, CheckResult{Contents: []string{"sintel.mkv"}, Media: small, NFO: "https://www.imdb.com/title/tt1727587/"}, 0))
	r = one(t, s.find(t, Query{Junk: true}))
	if r.Junk[0].Name != "mislabeled" || r.Junk[0].Detail.String() != "2160p stated, actually 1280 × 544" {
		t.Errorf("%+v", r.Junk)
	}
	a := r.Attributes
	if a.Codec != "H.264" || a.Audio != "AC-3" || a.Channels != "5.1" || !slices.Equal(a.Languages, []string{"de", "en"}) || r.Title == nil || r.Title.IMDb != "tt1727587" {
		t.Errorf("%+v %+v", a, r.Title)
	}
	check(t, s.Approve(r.GUID, true))
	stats, err := s.Stats()
	check(t, err)
	if stats.Overruled["mislabeled"] != 1 || len(one(t, s.find(t, Query{})).Overruled) != 1 {
		t.Errorf("%+v", stats)
	}
}

func TestSuspectsAreSuggested(t *testing.T) {
	s := open(t)
	upload := func(poster, name string) {
		posts := fakes.Upload("", []string{name}, 3, 0)
		for i := range posts {
			posts[i].Poster, posts[i].MessageID = poster, poster+posts[i].Subject
		}
		s.add(t, posts...)
	}
	for _, name := range []string{"debian-1", "fedora-2", "ubuntu-3"} {
		upload("Forger <fake@example.org>", name+".scr")
		upload("Anna <anna@example.org>", name+".rar")
	}
	suspects, err := s.Suspects()
	check(t, err)
	if len(suspects) != 1 || suspects[0].Fakes != 3 || !strings.HasPrefix(suspects[0].Poster, "Forger") {
		t.Errorf("%+v", suspects)
	}
	s.change(t, func(f *Filter) { f.BlockedPosters = []string{"fake@example.org"} })
	if suspects, _ := s.Suspects(); len(suspects) != 0 {
		t.Errorf("blocked already: %+v", suspects)
	}
	if r := s.find(t, Query{Junk: true})[0]; !slices.ContainsFunc(r.Junk, func(why Reason) bool { return why.Name == "blocked" && why.Detail.String() == "fake@example.org" }) {
		t.Errorf("%+v", r.Junk)
	}
}

func TestTitlesConnectReleases(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Freifunk Doku S01E03 720p", fakes.Volumes("doku", 1), 100, 0)...)
	s.add(t, fakes.Upload("Freifunk.Doku.S01E04E05.720p", fakes.Volumes("folge", 1), 100, 0)...)
	s.add(t, fakes.Upload("Sintel 2010 720p", fakes.Volumes("sintel", 1), 100, 0)...)
	pending, err := s.PendingTitles(10)
	check(t, err)
	if len(pending) != 2 {
		t.Fatalf("%+v", pending)
	}
	check(t, s.SaveTitle("tv:freifunk doku", &Title{Series: true, Name: "Freifunk-Doku", Year: 2020, TVDB: 77, TVmaze: 5}))
	check(t, s.SaveTitle("movie:sintel:2010", nil))
	if pending, _ := s.PendingTitles(10); len(pending) != 0 {
		t.Errorf("%+v", pending)
	}
	keys, known, err := s.TitleKeys(IDKey("tvdb", true, "77"))
	check(t, err)
	if !known || len(s.find(t, Query{Titles: keys})) != 2 {
		t.Errorf("%q", keys)
	}
	one1, five := 1, 5
	if r := one(t, s.find(t, Query{Titles: keys, Season: &one1, Episode: &five})); r.Attributes.Code() != "S01E04-E05" || r.Title.TVmaze != 5 {
		t.Errorf("%+v", r)
	}
	if _, known, _ := s.TitleKeys("imdb:tt0000001"); known {
		t.Error("unknown ID counts as known")
	}
	// The same series under another ID is completed, not duplicated
	check(t, s.SaveTitle("imdb:tt7", &Title{Series: true, Name: "Freifunk-Doku", IMDb: "tt7", TVmaze: 5, Minutes: 45}))
	if r := s.find(t, Query{Text: "freifunk"})[0]; r.Title.IMDb != "tt7" || r.Title.TVDB != 77 || r.Title.Minutes != 45 {
		t.Errorf("%+v", r.Title)
	}
}

func TestSearchKnowsOtherSpellings(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Sintel.2010.German.1080p.WEB-DL.x264", fakes.Volumes("sintel", 1), 100, 0)...)
	for text, want := range map[string]int{"sintel h.264": 1, "sintel h264": 1, "sintel x264": 1, "sintel x265": 0, "sintel webdl": 1, "sintel deutsch": 1,
		"sintel englisch": 0, "sintel -h264": 0, "sintel -x265": 1, "sintel web-dl 1080p": 1, "sintel 4k": 0} {
		if got := len(s.find(t, Query{Text: text})); got != want {
			t.Errorf("%q: %d results instead of %d", text, got, want)
		}
	}
}

func TestBetterQualityComesFirst(t *testing.T) {
	s := open(t)
	for _, name := range []string{"Sintel 2010 DVDRip XviD", "Sintel 2010 1080p BluRay x264", "Sintel 2010 720p HDTV x264"} {
		s.add(t, fakes.Upload(name, fakes.Volumes(strings.ReplaceAll(name, " ", ""), 1), 100, 0)...)
	}
	got := names(s.find(t, Query{Text: "sintel", Sort: "relevance"}))
	if len(got) != 3 || !strings.Contains(got[0], "1080p") || !strings.Contains(got[2], "DVDRip") {
		t.Errorf("%q", got)
	}
}

func TestNewRulesApplyToStoredReleases(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Sintel 2010 1080p", fakes.Volumes("sintel", 1), 100, 0)...)
	check(t, s.Recalculate(t.Context(), func(_, _ int64) { t.Error("nothing to do") }))
	_, err := s.db.exec("UPDATE releases SET attributes = '', title_key = '', search = ''")
	check(t, err)
	_, err = s.db.exec(saveRules, "0")
	check(t, err)
	steps := 0
	check(t, s.Recalculate(t.Context(), func(_, _ int64) { steps++ }))
	if r := one(t, s.find(t, Query{Text: "sintel"})); r.Attributes.Resolution != "1080p" || r.titleKey != "movie:sintel:2010" || steps != 2 {
		t.Errorf("%+v, %d steps", r, steps)
	}
}

func TestNewRulesCorrectSamplesAndTitles(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Sintel 2010 1080p", fakes.Volumes("sintel", 1), 100, 0)...)
	check(t, s.SaveTitle("movie:sintel:2010", &Title{Name: "Sintel", Year: 2010, IMDb: "tt1727587", Minutes: 90}))
	check(t, s.SaveTitle("movie:der koenig:1994", nil))
	damaged := []media.Track{{Codec: "AC-3", Channels: 6, Language: "g\x00er"}} // PostgreSQL cannot read this as JSON
	excerpt := CheckResult{Contents: []string{"Sample/sintel-sample.mkv"}, Media: &media.Info{Seconds: 60, Width: 1920, Height: 1080, Audio: damaged}}
	check(t, s.SaveCheck(s.find(t, Query{Text: "sintel", Junk: true})[0].ID, excerpt, 0))
	_, err := s.db.exec(saveRules, "5")
	check(t, err)
	check(t, s.Recalculate(t.Context(), func(_, _ int64) {}))
	var short, reset, due int
	check(t, s.db.row("SELECT (SELECT count(*) FROM releases WHERE notes LIKE '%why.short%' OR media LIKE '%60%'),"+
		" (SELECT count(*) FROM releases WHERE media LIKE '{\"seconds\":0,\"width\":1920,%'), (SELECT count(*) FROM title_keys WHERE fetched = 0)").Scan(&short, &reset, &due))
	if short != 0 || reset != 1 || due != 1 {
		t.Errorf("%d still count as short, %d were reset, %d titles are due", short, reset, due)
	}
}

func TestPacksKeepEveryArticle(t *testing.T) {
	var segments []Segment
	for i := range 3000 {
		segments = append(segments, Segment{i + 1, strings.Repeat("ä", i%40) + "@x", int64(i) * 1000})
	}
	got, err := unpack(pack(quickly, segments))
	if err != nil || !slices.Equal(got, segments) {
		t.Errorf("%d articles, %v", len(got), err)
	}
	for _, broken := range [][]byte{nil, {1, 2, 3}, pack(quickly, segments)[:50]} {
		if _, err := unpack(broken); err == nil {
			t.Error("damaged list counts as valid")
		}
	}
	var b bitmap
	if !b.add(9) || b.add(9) || !b.add(1) || len(b) != 2 {
		t.Errorf("%b", b)
	}
}

func TestStrangeTextIsStored(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("De\x00bian \xff 'x' \\ 12", fakes.Volumes("debian'\\", 1), 2, 0)...)
	r := one(t, s.find(t, Query{Text: "debian 'x'"}))
	check(t, s.SaveCheck(r.ID, CheckResult{Contents: []string{"a\x00b\xff"}, NFO: "x\x00\xff", Fingerprint: "a\x00"}, 0))
	if r := one(t, s.find(t, Query{})); r.Contents[0] != "ab\uFFFD" {
		t.Errorf("%q", r.Contents)
	}
}

// Random names have to get their turn even if named releases keep arriving.
func TestRandomNamesGetTheirShare(t *testing.T) {
	s := open(t)
	for i := range 6 {
		s.add(t, fakes.Upload("", fakes.Volumes(fmt.Sprintf("debian-1%d.0-amd64", i), 2), 400, time.Duration(i)*time.Hour)...)
	}
	for _, name := range hiddenNames[:3] {
		s.add(t, fakes.Upload("", fakes.Volumes(name, 2), 400, 48*time.Hour)...)
	}
	for limit, want := range map[int]string{8: "nnnrnnnr", 4: "nnnr", 20: "nnnrnnnrr", 1: "n"} {
		waiting, err := s.Unchecked(limit)
		check(t, err)
		order := ""
		for _, r := range waiting {
			if parse.NameFlags(r.Name) != 0 {
				order += "r"
			} else {
				order += "n"
			}
		}
		if order != want {
			t.Errorf("limit %d: %s, want %s", limit, order, want)
		}
	}
}

func TestRandomNamesAreNotDeletedBeforeTheCheck(t *testing.T) {
	defer func(before int) { maxWaiting = before }(maxWaiting)
	s := open(t)
	for i, name := range hiddenNames[:3] {
		s.add(t, fakes.Upload("", fakes.Volumes(name, 2), 400, time.Duration(200+i)*time.Hour)...)
	}
	s.add(t, fakes.Upload("", fakes.Volumes(hiddenNames[3], 2), 400, 210*time.Hour)[:300]...) // incomplete, so it is never checked
	_, err := s.db.exec("UPDATE releases SET updated = updated - 40 * 3600")
	check(t, err)
	_, err = s.db.exec("UPDATE groups SET exhausted = TRUE")
	check(t, err)
	purge := func(when string, want int64) {
		t.Helper()
		if removed, err := s.Purge(); err != nil || removed != want {
			t.Errorf("%s: %d deleted, want %d, %v", when, removed, want, err)
		}
	}
	purge("only the incomplete one goes", 1)
	waiting, err := s.Unchecked(10)
	check(t, err)
	if len(waiting) != 3 {
		t.Fatalf("%d are waiting", len(waiting))
	}
	check(t, s.SaveCheck(waiting[0].ID, CheckResult{Fingerprint: "x"}, 0))
	purge("checked, no name found", 1)
	maxWaiting = 1
	purge("too many, the older one goes", 1)
	s.change(t, func(f *Filter) { f.Resolve = false })
	purge("nobody looks for names", 1)
}
