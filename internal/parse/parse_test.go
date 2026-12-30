package parse

import "testing"

func TestSubjects(t *testing.T) {
	cases := []struct {
		subject string
		part    int
		parts   int
		want    File
	}{
		{`[01/15] - "debian-12.part01.rar" yEnc (7/50)`, 7, 50, File{Number: 1, Total: 15, Name: "debian-12.part01.rar", Base: "debian-12", Volume: true}},
		{`Some Title [03/20] "file.r00" yEnc (01/66) 12345678`, 1, 66, File{Number: 3, Total: 20, Name: "file.r00", Base: "file", Volume: true, Prefix: "Some Title"}},
		{`(05/10) "Film.H.264.part1.rar" - 1,2 GB - yEnc (3/33)`, 3, 33, File{Number: 5, Total: 10, Name: "Film.H.264.part1.rar", Base: "Film.H.264", Volume: true}},
		{`[12345]-[FULL]-[#a.b.linux]-[ Fedora.40.Workstation ]-[01/15] - "f40.vol003+04.par2" yEnc (2/9)`, 2, 9,
			File{Number: 1, Total: 15, Name: "f40.vol003+04.par2", Base: "f40", Volume: true, Prefix: "Fedora.40.Workstation"}},
		{`Artist - Album - 01 Song.mp3 yEnc (1/20)`, 1, 20, File{Number: -1, Name: "01 Song.mp3", Base: "01 Song", Prefix: "Artist - Album"}},
		{`Foo (2024) [1/2] - "foo.epub" yEnc (1/1)`, 1, 1, File{Number: 1, Total: 2, Name: "foo.epub", Base: "foo", Prefix: "Foo (2024)"}},
		{`File 3 of 9: "cd1.7z.002" yEnc (4/7)`, 4, 7, File{Number: 3, Total: 9, Name: "cd1.7z.002", Base: "cd1", Volume: true}},
		{`"readme.txt" yEnc 345`, 1, 1, File{Number: -1, Name: "readme.txt", Base: "readme"}},
		{`My File.rar (1/50)`, 1, 50, File{Number: -1, Name: "My File.rar", Base: "My File", Volume: true}},
		{`"Movie.x264.mkv" (3/5) yEnc`, 3, 5, File{Number: -1, Name: "Movie.x264.mkv", Base: "Movie.x264"}},
		{`bdQ65NZhFtSqBJk4K4S3.part08.rar Das.Dorf.2004.German.DL.1080p.WEBDL.x264-MTZ (1221/2101)`, 1221, 2101,
			File{Number: -1, Name: "bdQ65NZhFtSqBJk4K4S3.part08.rar", Base: "bdQ65NZhFtSqBJk4K4S3", Volume: true, Prefix: "Das.Dorf.2004.German.DL.1080p.WEBDL.x264-MTZ"}},
		{`Star Saga German DL 1080p BluRay x264 - MTZ 43758903-sw-1080p.part016.rar 512000 (0470/2101)`, 470, 2101,
			File{Number: -1, Name: "43758903-sw-1080p.part016.rar", Base: "43758903-sw-1080p", Volume: true, Prefix: "Star Saga German DL 1080p BluRay x264 - MTZ"}},
		{`Sintel.2010.German x7Yq.vol003+04.par2 512000 yEnc (2/9)`, 2, 9,
			File{Number: -1, Name: "x7Yq.vol003+04.par2", Base: "x7Yq", Volume: true, Prefix: "Sintel.2010.German"}},
		{`Doku.S01 1080p.H.264 Teil yEnc (2/9)`, 2, 9, File{Number: -1, Name: "Doku.S01 1080p.H.264 Teil", Base: "Doku.S01 1080p.H.264 Teil"}},
		{`(01/15) "x.rar" yEnc`, 1, 1, File{Number: 1, Total: 15, Name: "x.rar", Base: "x", Volume: true}},
	}
	for _, c := range cases {
		part, ok := SplitPart(c.subject)
		if !ok || part.Number != c.part || part.Total != c.parts {
			t.Errorf("%s: part %d/%d, ok=%v", c.subject, part.Number, part.Total, ok)
			continue
		}
		got, ok := part.Describe()
		got.Subject = ""
		if !ok || got != c.want {
			t.Errorf("%s:\n  got  %+v\n  want %+v", c.subject, got, c.want)
		}
	}
}

func TestTextPostsAreIgnored(t *testing.T) {
	for _, subject := range []string{"Hello everyone", "Re: Poem (1/2)", "Doku.S01 1080p.H.264 Teil (2/9)", "who has film.rar for me?", `"x.rar" (0/9)`, "", "(", "(1/", "(1/2", "()"} {
		if part, ok := SplitPart(subject); ok {
			if file, ok := part.Describe(); ok {
				t.Errorf("%q counts as a file: %+v", subject, file)
			}
		}
	}
}

func TestAllPartsShareOneSubject(t *testing.T) {
	first, _ := SplitPart(`x [1/2] "a.rar" yEnc (1/9)`)
	other, _ := SplitPart(`x [1/2] "a.rar" yEnc (7/9)`)
	if first.Canonical() != other.Canonical() || first.Canonical() != `x [1/2] "a.rar" yEnc (1/9)` {
		t.Error(first.Canonical(), other.Canonical())
	}
}

func TestReadability(t *testing.T) {
	cases := map[string]int{
		"a8f3c0d19e77b2aa4410": Obfuscated, "xK9dQ2mZ7tLp4": Obfuscated,
		"550e8400-e29b-41d4-a716-446655440000": Obfuscated,
		"debian12amd64":                        0, "BigBuckBunny2008": 0, "ubuntu-24.04": 0, "Donaudampfschiff": 0,
		"2001-01-01-2002-02-02": 0, "Käse_Übersicht": 0, "日本語のタイトル": 0, "Тест релиз": 0,
		"\uFFFD\uFFFD\uFFFDab": Garbled, "~~##!!..--ab": Garbled,
	}
	for name, want := range cases {
		if got := NameFlags(name); got != want {
			t.Errorf("%q: %b instead of %b", name, got, want)
		}
	}
	readable := File{Base: "a8f3c0d19e77b2aa4410", Prefix: "Fedora Live"}
	if readable.Unreadable() != 0 {
		t.Error("a readable title should be enough")
	}
	for title, want := range map[string]int{"0e8612c93895d162.rar": Obfuscated, "Fedora Live.rar": 0} {
		if got := (File{Base: "a8f3c0d19e77b2aa4410", Prefix: title}).Unreadable(); got != want {
			t.Errorf("%s: %b", title, got)
		}
	}
}

func TestCategories(t *testing.T) {
	cases := []struct {
		name, group, file string
		want              int
	}{
		{"debian-12.9-amd64-netinst", "alt.binaries.test", "a.part1.rar", 4020},
		{"Fedora Workstation x86_64", "alt.binaries.linux", "a.part1.rar", 4000},
		{"Doku S01E03 720p", "alt.binaries.test", "a.part1.rar", 5040},
		{"Sintel 2010 2160p UHD", "alt.binaries.test", "a.part1.rar", 2045},
		{"Album", "alt.binaries.sounds.mp3", "a.rar", 3010},
		{"Album", "alt.binaries.test", "01.flac", 3040},
		{"Effi Briest", "alt.binaries.test", "effi.epub", 7020},
		{"Irgendwas", "alt.binaries.test", "a.rar", 8010},
		// files come before the name, the name before the group
		{"Album 1080p", "alt.binaries.hdtv", "01.flac", 3040},
		{"Sintel 2010 1080p", "alt.binaries.tv", "a.rar", 2040},
		{"Irgendwas", "alt.binaries.tv", "a.rar", 5000},
		{"Konzert 2019 720p BluRay", "alt.binaries.sounds.lossless", "k.mkv", 3020},
		{"Kurzfilm S01E02 1080p", "alt.binaries.multimedia.anime", "a.mkv", 5070},
		{"LibriVox - Effi Briest", "alt.binaries.test", "01.mp3", 3030},
		{"Heimwerker Magazin Nr 5 2024", "alt.binaries.test", "h.pdf", 7010},
		{"Freie App 2.1", "alt.binaries.test", "app.apk", 4070},
		{"Doku 2019 German DVDRip XviD", "alt.binaries.test", "a.rar", 2030},
		{"Homebrew NSW", "alt.binaries.games", "a.rar", 1000},
		// groups for adults also receive ordinary films, and one word alone proves nothing
		{"Serie.S05E10.German.720p.BluRay.x264-GRP", "alt.binaries.b4e.erotica", "a.part1.rar", 5040},
		{"Film.2010.German.720p.BluRay.x264-GRP", "alt.binaries.b4e.erotica", "a.part1.rar", 2040},
		{"Irgendwas", "alt.binaries.b4e.erotica", "a.rar", 6000},
		{"Film.2010.German.XXX.720p.x264-GRP", "alt.binaries.test", "a.part1.rar", 6000},
		{"German Milf Porn", "alt.binaries.german.movie", "a.part1.rar", 6000},
		{"Fucking.Film.2010.German.1080p.BluRay.x264-GRP", "alt.binaries.test", "a.part1.rar", 2040},
	}
	for _, c := range cases {
		if got := Categorize(Evidence{Name: c.name, Described: Describe(c.name), Groups: []string{c.group}, Files: []string{c.file}}); got != c.want {
			t.Errorf("%s: %d instead of %d", c.name, got, c.want)
		}
	}
}

func FuzzSubject(f *testing.F) {
	f.Add(`[1/2] - "a.rar" yEnc (1/2)`)
	f.Add("((((1/2/3)))) yEnc \"")
	f.Fuzz(func(t *testing.T, subject string) {
		if part, ok := SplitPart(subject); ok {
			if part.Number < 1 || part.Number > part.Total {
				t.Fatalf("%q: %d/%d", subject, part.Number, part.Total)
			}
			if file, ok := part.Describe(); ok {
				file.Unreadable()
				Categorize(Evidence{Name: file.Prefix, Described: Describe(file.Prefix), Files: []string{file.Name}})
			}
		}
	})
}

func BenchmarkSplitPart(b *testing.B) {
	for b.Loop() {
		SplitPart(`Some Title [03/20] - "file.part03.rar" yEnc (17/66) 12345678`)
	}
}
