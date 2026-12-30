package store

import (
	"slices"
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/media"
	"newzdex/internal/parse"
)

const enough = 400 // parts, so that even 2160p has a plausible size

func (s *Store) include(t *testing.T, lines ...string) {
	t.Helper()
	s.change(t, func(f *Filter) { f.Include = lines })
}

func TestOnlyWantedTermsAreStored(t *testing.T) {
	german := []string{"Freie.Doku.2023.German.DL.2160p.UHD.BluRay.x265-XYZ", "Freie.Doku.2022.GERMAN.1080p.WEB-DL.H264-ABC", "Offenes_Buch_Deutsch.epub"}
	other := []string{"Free.Docu.2023.English.2160p.BluRay.HEVC-ABC", "Germany.Travel.Guide.1080p.WEB.H264-QRS", "debian-12.iso"}
	stem := func(name string) string {
		if parse.Extension(name) != "" {
			return name
		}
		return name + ".rar"
	}
	cases := []struct {
		lines []string
		want  []string
	}{
		{[]string{"german"}, german}, {[]string{"deutsch"}, german},
		{[]string{"german 4k"}, german[:1]}, {[]string{"german -bluray"}, german[1:]},
		{[]string{"xyz", "debian"}, []string{german[0], "debian-12"}},
		{[]string{"epub", "hevc english"}, []string{german[2], other[0]}},
		{[]string{"-xvid 2160p"}, []string{german[0], other[0]}},
	}
	for _, c := range cases {
		s := open(t)
		s.include(t, c.lines...)
		read, dropped := 0, 0
		for _, name := range append(slices.Clone(german), other...) {
			posts := fakes.Upload("", []string{stem(name)}, enough, 0)
			read, dropped = read+len(posts), dropped+s.add(t, posts...)
		}
		var want []string
		for _, name := range c.want {
			want = append(want, parse.ChooseName("", trimmed(name)))
		}
		got := names(s.find(t, Query{}))
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || dropped != read-len(want)*enough {
			t.Errorf("%q takes in %q instead of %q, %d of %d dropped", c.lines, got, want, dropped, read)
		}
		if hidden := s.find(t, Query{Junk: true}); len(hidden) != 0 {
			t.Errorf("%q: stored and hidden again right away: %q", c.lines, names(hidden))
		}
		if total, _, err := s.Rejects("unwanted", 10, 0); err != nil || total != len(german)+len(other)-len(want) {
			t.Errorf("%q: %d in the log, %v", c.lines, total, err)
		}
	}
}

// Whoever only wants certain resolutions gets them in every spelling, and nothing that
// does not name one.
func TestOnlyWantedResolutionsAreStored(t *testing.T) {
	s := open(t)
	s.include(t, "german 2160p", "german 1440p", "german 1080p", "german 720p")
	want := []string{"Film.1.2020.German.DL.UHD.BluRay.x265-XYZ", "Film.2.2020.German.1440p.WEB.x265-XYZ", "Film.3.2020.German.HDTV1080p.x264-XYZ",
		"Film.4.2020.German.DL.BluRay.720px264-XYZ", "Film.5.2020.German.DL.1080.BluRay.x264-XYZ"}
	for _, name := range append(slices.Clone(want), "Film.6.2020.German.BDRip.x264-XYZ", "Film.7.2020.German.DVDRip.XviD-XYZ", "Film.8.2020.German.576p.x264-XYZ", "Film.9.2020.English.1080p.x264-XYZ") {
		s.add(t, fakes.Upload("", []string{name + ".rar"}, enough, 0)...)
	}
	s.add(t, fakes.Upload("Film 10 (2020) German BluRay x264", []string{"xyz-film10.1080p.rar"}, enough, 0)...)
	got := names(s.find(t, Query{}))
	slices.Sort(got)
	if len(got) != len(want)+1 || !slices.Contains(got, want[2]) || slices.Contains(got, "Film.6.2020.German.BDRip.x264-XYZ") {
		t.Errorf("%q", got)
	}
	if hidden := s.find(t, Query{Junk: true}); len(hidden) != 0 {
		t.Errorf("stored and hidden again right away: %q", names(hidden))
	}
	if found := s.find(t, Query{Tags: [][]string{{parse.Tag("resolution", "1080p")}}}); len(found) != 3 {
		t.Errorf("1080p: %q", names(found))
	}
}

func trimmed(name string) string {
	if ext := parse.Extension(name); ext != "" {
		return name[:len(name)-len(ext)-1]
	}
	return name
}

// What belongs to a wanted upload is taken along, even if its own name does not
// match. A foreign upload with the same counter must not sneak in.
func TestCompanionsOfWantedFilesAreKept(t *testing.T) {
	s := open(t)
	s.include(t, "german")
	files := append([]string{"xyz-doku-sample.mkv", "cover.jpg"}, fakes.Volumes("Freie.Doku.2022.German.1080p.WEB-DL.H264-XYZ", 2)...)
	s.add(t, fakes.Upload("", files, 60, 0)...)
	if r := one(t, s.find(t, Query{})); r.Files != 4 || r.Completion != 100 {
		t.Errorf("%d files, %v %%", r.Files, r.Completion)
	}
	foreign := fakes.Upload("", append([]string{"cover.jpg"}, fakes.Volumes("Free.Docu.2022.1080p.WEB-DL.H264-QRS", 3)...), 60, 0)
	for i := range foreign {
		foreign[i].Poster = "b@example.org"
	}
	if dropped := s.add(t, foreign...); dropped != 3*60 {
		t.Errorf("%d dropped", dropped)
	}
	one(t, s.find(t, Query{}))
}

// For random names the result of the check decides, including the audio track.
func TestRandomNamesAreJudgedOnceResolved(t *testing.T) {
	s := open(t)
	s.include(t, "deutsch")
	for _, name := range hiddenNames[:3] {
		if dropped := s.add(t, fakes.Upload("", []string{name + ".rar"}, enough, 0)...); dropped != 0 {
			t.Fatalf("%d dropped", dropped)
		}
	}
	waiting, err := s.Unchecked(10)
	check(t, err)
	if len(waiting) != 3 {
		t.Fatalf("%d waiting for the check", len(waiting))
	}
	spoken := &media.Info{Seconds: 3000, Width: 1920, Height: 1080, Audio: []media.Track{{Codec: "AC-3", Language: "ger"}}}
	for i, result := range []CheckResult{
		{Resolved: parse.Candidate{Name: "Sintel.2010.German.1080p.WEB-DL.H.264-DEMO", Source: "par2"}},
		{Resolved: parse.Candidate{Name: "Tears.of.Steel.2012.1080p.WEB-DL.H.264-DEMO", Source: "nfo"}, Media: spoken},
		{Resolved: parse.Candidate{Name: "Big.Buck.Bunny.2008.1080p.WEB-DL.H.264-DEMO", Source: "nfo"}},
	} {
		check(t, s.SaveCheck(waiting[i].ID, result, parse.Password))
	}
	if got := names(s.find(t, Query{Sort: "name", Ascending: true})); len(got) != 2 || got[0][:6] != "Sintel" || got[1][:5] != "Tears" {
		t.Errorf("%q", got)
	}
	r := one(t, s.find(t, Query{Junk: true}))
	if !slices.Equal(reasonNames(r), []string{"unwanted"}) || r.Junk[0].Detail.String() != "Wanted: deutsch" {
		t.Errorf("%+v", r.Junk)
	}
	stats, err := s.Stats()
	check(t, err)
	if stats.Releases != 2 || stats.Reasons["unwanted"] != 1 {
		t.Errorf("%+v", stats)
	}

	s.change(t, func(f *Filter) { f.Resolve = false }) // then nothing can be learned about random names
	s.change(t, func(f *Filter) { f.Unreadable = false })
	if dropped := s.add(t, fakes.Upload("", []string{hiddenNames[3] + ".rar"}, 5, 0)...); dropped != 5 {
		t.Errorf("%d dropped", dropped)
	}
}

func TestChangingTheTermsLater(t *testing.T) {
	s := open(t)
	upload := func(name string) { s.add(t, fakes.Upload("", []string{name + ".rar"}, 3, 0)...) }
	marks := func() (low, high int64) {
		check(t, s.db.row("SELECT low, high FROM groups").Scan(&low, &high))
		return low, high
	}
	upload("debian-12")
	upload("fedora-41")
	_, err := s.db.exec("UPDATE groups SET low = 100, high = 900")
	check(t, err)
	if p, err := s.PreviewInclude([]string{"debian"}); err != nil || p != (Preview{1, 2}) {
		t.Errorf("%+v, %v", p, err)
	}

	s.include(t, "debian")
	if low, _ := marks(); low != 100 {
		t.Error("narrowing down restarts the backfill")
	}
	if r := one(t, s.find(t, Query{Junk: true})); r.Name != "fedora-41" {
		t.Errorf("%s is hidden", r.Name)
	}
	upload("alpine-3")
	_, err = s.db.exec("UPDATE releases SET updated = 0")
	check(t, err)
	if removed, err := s.Purge(); err != nil || removed != 0 {
		t.Errorf("%d deleted during the grace period, %v", removed, err)
	}

	s.include(t, "debian", "alpine")
	if low, high := marks(); low != high+1 {
		t.Errorf("widening does not read again: %d, %d", low, high)
	}
	upload("alpine-3") // dropped the first time, that must not stick
	if got := s.find(t, Query{}); len(got) != 2 {
		t.Errorf("%q", names(got))
	}

	s.change(t, func(f *Filter) { f.MinSizeMB = 1 }) // other rules do not extend the grace period
	filter := s.Settings().Filter
	if filter.IncludeChanged < time.Now().Unix()-60 {
		t.Error("time of the change is lost")
	}
	filter.IncludeChanged -= 4 * day
	check(t, s.save("filter", filter))
	if removed, err := s.Purge(); err != nil || removed != 1 {
		t.Errorf("%d deleted after the grace period, %v", removed, err)
	}
	if total, log, err := s.Rejects("unwanted", 10, 0); err != nil || total != 2 || log[0].Name != "fedora-41" {
		t.Errorf("%+v, %v", log, err)
	}

	for _, useless := range []string{"***", "-english"} {
		filter.Include = []string{useless}
		if err := s.SaveFilter(filter); err == nil {
			t.Errorf("%q is accepted", useless)
		}
	}
}

func TestSearchByAttributes(t *testing.T) {
	s := open(t)
	for _, name := range []string{"Freie.Doku.2023.German.DL.2160p.UHD.BluRay.x265-XYZ", "Freie.Doku.2022.German.1080p.WEB-DL.H264-ABC",
		"Berlin.German.History.2020.English.1080p.BluRay.H264-XYZ"} {
		s.add(t, fakes.Upload("", []string{name + ".rar"}, enough, 0)...)
	}
	cases := []struct {
		tags [][]string
		want int
	}{
		{[][]string{{"language:de"}}, 2}, {[][]string{{"language:de"}, {"resolution:2160p"}}, 1},
		{[][]string{{"resolution:2160p", "resolution:1080p"}}, 3}, {[][]string{{"source:bluray"}, {"release_group:xyz"}}, 2},
		{[][]string{{"language:de"}, {"source:hdtv"}}, 0},
	}
	for _, c := range cases {
		if got := s.find(t, Query{Tags: c.tags}); len(got) != c.want {
			t.Errorf("%q: %q", c.tags, names(got))
		}
	}
	if got := s.find(t, Query{Text: "berlin", Tags: [][]string{{"language:de"}}, Sort: "relevance"}); len(got) != 0 {
		t.Errorf("title counts as a language: %q", names(got))
	}
	if got := s.find(t, Query{Text: "language:de"}); len(got) != 0 {
		t.Errorf("marker can be typed in: %q", names(got))
	}
}

// Reading everything again takes hours, so it only happens if something was missed.
func TestOnlyWiderTermsReadAgain(t *testing.T) {
	for _, c := range []struct {
		before, after []string
		again         bool
	}{
		{nil, []string{"german"}, false},
		{[]string{"german"}, []string{"german 2160p", "German 1080p"}, false},
		{[]string{"german"}, []string{"german -xvid"}, false},
		{[]string{"german 1080p", "german 720p"}, []string{"720p german web"}, false},
		{[]string{"german 1080p"}, []string{"german"}, true},
		{[]string{"german 1080p"}, []string{"german 1080p", "german 720p"}, true},
		{[]string{"german -xvid"}, []string{"german"}, true},
		{[]string{"german"}, nil, true},
	} {
		s := open(t)
		s.include(t, c.before...)
		_, err := s.db.exec("UPDATE groups SET low = 100, high = 900")
		check(t, err)
		s.include(t, c.after...)
		var low int64
		check(t, s.db.row("SELECT low FROM groups").Scan(&low))
		if again := low != 100; again != c.again {
			t.Errorf("%q -> %q: reads again: %v", c.before, c.after, again)
		}
	}
}
