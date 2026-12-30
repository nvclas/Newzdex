package parse

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"newzdex/internal/media"
)

func TestDescribe(t *testing.T) {
	none := []string{}
	cases := map[string]Attributes{
		"Big.Buck.Bunny.2008.1080p.WEB-DL.DDP5.1.H.264-BLENDER": {Title: "Big Buck Bunny", Year: 2008, Season: -1, Episode: -1, LastEpisode: -1,
			Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Audio: "E-AC-3", Channels: "5.1", Languages: none, Group: "BLENDER"},
		"Der_lange_Weg_2012_German_DL_DTS_2160p_UHD_BluRay_HDR_HEVC-GRP": {Title: "Der lange Weg", Year: 2012, Season: -1, Episode: -1, LastEpisode: -1,
			Resolution: "2160p", Source: "BluRay", Codec: "H.265", HDR: "HDR", Audio: "DTS", Languages: []string{"de"}, Multi: true, Group: "GRP"},
		"Freifunk.Doku.S01E03E04.GERMAN.720p.WEBRip.x264.AAC2.0-ABC[xyz]": {Title: "Freifunk Doku", Season: 1, Episode: 3, LastEpisode: 4,
			Resolution: "720p", Source: "WEBRip", Codec: "H.264", Audio: "AAC", Channels: "2.0", Languages: []string{"de"}, Group: "ABC"},
		"2012.2009.PROPER.1080p.BluRay.x265": {Title: "2012", Year: 2009, Season: -1, Episode: -1, LastEpisode: -1,
			Resolution: "1080p", Source: "BluRay", Codec: "H.265", Languages: none, Version: "PROPER"},
		"[Kollektiv] Kurzfilme - S02 [1080p][FLAC]": {Title: "Kurzfilme", Season: 2, Episode: -1, LastEpisode: -1,
			Resolution: "1080p", Audio: "FLAC", Languages: none, Group: "Kollektiv"},
		"Tagesschau 2026-12-24 720p WEB h264": {Title: "Tagesschau", Season: -1, Episode: -1, LastEpisode: -1, AirDate: "2026-12-24",
			Resolution: "720p", Source: "WEB-DL", Codec: "H.264", Languages: none},
		"Doku 3x07 French.Subbed HDTV":  {Title: "Doku", Season: 3, Episode: 7, LastEpisode: 7, Source: "HDTV", Languages: none},
		"debian-12.9.0-amd64-netinst":   {Title: "debian-12.9.0-amd64-netinst", Season: -1, Episode: -1, LastEpisode: -1, Languages: none},
		"Autor - Ein Jahr 1984 (epub)":  {Title: "Autor - Ein Jahr 1984 (epub)", Year: 1984, Season: -1, Episode: -1, LastEpisode: -1, Languages: none},
		"Alter.Film.1931.DVDRip.DTS-HD": {Title: "Alter Film", Year: 1931, Season: -1, Episode: -1, LastEpisode: -1, Source: "DVD", Audio: "DTS-HD", Languages: none},
	}
	for name, want := range cases {
		if got := Describe(name); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n  got  %+v\n  want %+v", name, got, want)
		}
	}
}

func TestEpisodesWithoutSeason(t *testing.T) {
	for name, want := range map[string]struct {
		title, code string
	}{
		"Naruto Shippuden E446 German 1080p":                                              {"Naruto Shippuden", "E446"},
		"One Piece (German) E1157 Sup By Somebody 1080p AV1":                              {"One Piece", "E1157"},
		"Captain.Future.Ep.01.Remastered.German.AC3.720p":                                 {"Captain Future", "E01"},
		".Der.Alte.-.E349.Oder du stirbst.2010.German.HDTV.720p.-.TVFan.":                 {"Der Alte", "E349"},
		"Abenteuer.Wildnis.E01.Projekt.Kodiak.GERMAN.DOKU.1080p.BluRay.x264-GRP":          {"Abenteuer Wildnis", "E01"},
		"Das Traumschiff - Folge_74 - Macau - (2015) - (German) HD 720p":                  {"Das Traumschiff", "E74"},
		"Earth (2025)_E04 (German) - Dup By Somebody 1080p AV1 SDR":                       {"Earth", "E04"},
		"Ranma E01-80(German) 1080p":                                                      {"Ranma", "E01-E80"},
		"Doku.E01E02.German.720p.HDTV.x264-GRP":                                           {"Doku", "E01-E02"},
		"Free! Eternal Summer Episode 7 ger sub [720p]":                                   {"Free! Eternal Summer", "E07"},
		"grp-serie-e05-720 720p":                                                          {"grp-serie", "E05"},
		"Serie.S02E05.Folge.17.German.720p.HDTV.x264-GRP":                                 {"Serie", "S02E05"},
		"Star.Wars.Episode.2.German.1080p.BluRay.x264-GRP":                                {"Star Wars Episode 2", ""},
		"Krieg.der.Sterne.Episode.5.1980.German.1080p.BluRay.x264-GRP":                    {"Krieg der Sterne Episode 5", ""},
		"Star.Wars.Die.dunkle.Bedrohung.Episode.1.1999.German.1080p.BluRay.x264-GRP":      {"Star Wars Die dunkle Bedrohung Episode 1", ""},
		"Krieg der Sterne Episode 5 (1980) German 1080p BluRay x264-GRP":                  {"Krieg der Sterne Episode 5", ""},
		"Krieg.der.Sterne.Episode.4.Eine.neue.Hoffnung.1977.German.1080p.BluRay.x264-GRP": {"Krieg der Sterne Episode 4 Eine neue Hoffnung", ""},
		"Strong.World.Episode.0.2010.German.1080p.BluRay.x264-GRP":                        {"Strong World Episode 0", ""},
		"Strong.World.Episode.0.German.DL.2010.1080p.BluRay.x264-GRP":                     {"Strong World Episode 0", ""},
		"Strong World: Episode 0(2010) German 1080p BluRay x264-GRP":                      {"Strong World: Episode 0", ""},
		"Ghiblies.Episode.2.German.DUBBED.2002.1080p.BluRay.x264-GRP":                     {"Ghiblies Episode 2", ""},
		"Midnight.Episode.1950.German.1080p.BluRay.x264-GRP":                              {"Midnight Episode", ""},
		"Episode.50.2011.German.720p.BluRay.x264-GRP":                                     {"Episode 50", ""},
		"Blue.Lock.The.Movie.Episode.Nagi.2024.German.1080p.BluRay.x264-GRP":              {"Blue Lock The Movie Episode Nagi", ""},
		"Eine.Serie.Episode.1000.German.1080p.WEB.x264-GRP":                               {"Eine Serie", "E1000"},
		"Eine.Doku.Episode.3.1939-1942.German.1080p.WEB.x264-GRP":                         {"Eine Doku", "E03"},
		"Eine.Sendung.Folge.1950.German.720p.HDTV.x264-GRP":                               {"Eine Sendung", "E1950"},
		"Tatort.E1200.Titel.2022.German.1080p.WEB.h264-GRP":                               {"Tatort", "E1200"},
		"Die.Rosenheim-Cops.E105.2007.German.HDTV.720p.x264-GRP":                          {"Die Rosenheim-Cops", "E105"},
		"Eine.Doku.Episode.5.Der.Anfang.2019.German.1080p.WEB.h264-GRP":                   {"Eine Doku", "E05"},
		"WALL-E.2008.German.DL.DTS.1080p.BluRay.x264-GRP":                                 {"WALL-E", ""},
		"E10.German.DOKU.720p.HDTV.x264-GRP":                                              {"E10", ""},
		"Ein Hoerspiel Folge 201 MP3":                                                     {"Ein Hoerspiel Folge 201 MP3", ""},
	} {
		got := Describe(name)
		if got.Title != want.title || got.Code() != want.code || got.Series() != (want.code != "") {
			t.Errorf("%s: %q %q", name, got.Title, got.Code())
		}
	}
	if words := Describe("Naruto Shippuden E07 German 1080p").SearchWords(); !slices.Contains(words, "07") {
		t.Errorf("%q", words)
	}
}

func TestTheEndOfTheTitleMayBeOpen(t *testing.T) {
	for name, want := range map[string]struct {
		full    string
		episode bool
	}{
		"The.Good.German.2006.1080p.BluRay.x264-GRP":            {"The Good German", false},
		"Der.Film.UNCUT.German.1998.720p.BluRay.x264-GRP":       {"Der Film UNCUT German", false},
		"Der.Film.German.S01E02.720p.HDTV.x264-GRP":             {"Der Film German", false},
		"Der.Film.German.DL.1998.720p.BluRay.x264-GRP":          {"", false},
		"Der.Film.1998.German.720p.BluRay.x264-GRP":             {"", false},
		"Ghiblies.Episode.2.German.1080p.BluRay.x264-GRP":       {"Ghiblies Episode 2", true},
		"Ghiblies.Episode.2.2002.German.1080p.BluRay.x264-GRP":  {"", false},
		"Eine.Serie.E446.German.1080p.WEB.x264-GRP":             {"", false},
		"Eine.Serie.S01E05.Episode.5.German.1080p.WEB.x264-GRP": {"", false},
	} {
		if got := Describe(name); got.FullTitle != want.full || got.EpisodeInTitle() != want.episode {
			t.Errorf("%s: %q %v", name, got.FullTitle, got.EpisodeInTitle())
		}
	}
	open := Describe("Der.Film.UNCUT.German.1998.720p.BluRay.x264-GRP")
	if a := open.WithLanguage(false); a.Title != "Der Film UNCUT German" || !slices.Equal(a.Languages, []string{"de"}) {
		t.Errorf("not looked up yet: %q %q", a.Title, a.Languages)
	}
	if a := open.WithLanguage(true); a.Title != "Der Film" || !slices.Equal(a.Languages, []string{"de"}) {
		t.Errorf("looked up: %q %q", a.Title, a.Languages)
	}
}

func TestLanguageBeforeTheDetails(t *testing.T) {
	for name, want := range map[string]struct{ title, languages string }{
		"Monster.der.Urzeit.GERMAN.DOKU.720p.HDTV.x264-TVP":      {"Monster der Urzeit", "de"},
		"Xenius.-.Hypnose.GERMAN.DOKU.WS.HDTV.720p.x264-MiSFiTS": {"Xenius - Hypnose", "de"},
		"Der.lange.Weg.German.AC3.DVDRiP.XViD-SONS":              {"Der lange Weg", "de"},
		"Der.lange.Weg.German.1080p.BluRay.x264-GRP":             {"Der lange Weg", "de"},
		"Dangerous Mind German DL 2002 1080p BluRay":             {"Dangerous Mind", "de"},
		"My Status (German) S01_E04 1080p":                       {"My Status", "de"},
		"The.Good.German.2006.1080p.BluRay.x264-GRP":             {"The Good German", ""},
		"The.German.Doctor.1080p.BluRay.x264-GRP":                {"The German Doctor", ""},
		"Woodstock.German.SUBBED.DOKU.720p.BluRay.x264-DEFLOW":   {"Woodstock German SUBBED DOKU", ""},
		"German.1080p.BluRay.x264-GRP":                           {"German", ""},
	} {
		if got := Describe(name); got.Title != want.title || strings.Join(got.Languages, ",") != want.languages {
			t.Errorf("%s: %q %q", name, got.Title, got.Languages)
		}
	}
}

func TestResolutionInManySpellings(t *testing.T) {
	for name, want := range map[string]string{
		"Der.Film.2012.German.DL.1440p.WEB.x265-GRP":           "1440p",
		"Der.Film.2012.German.2560x1072.WEB.x265-GRP":          "1440p",
		"Der.Film.2012.German.DL.1080p.UHD.BluRay.x265-GRP":    "1080p", // made from a 4K disc
		"Der.Film.2012.German.COMPLETE.UHD.BLURAY-GRP":         "2160p",
		"Der.Film.2012.German.DL.BluRay.1080px264-GRP":         "1080p",
		"Der.Film.2012.German.HDTV1080p.x264-GRP":              "1080p",
		"Der.Film.2012.German.DL.1080.BluRay.x264-GRP":         "1080p",
		"Der Film (2012) German DL Full HD BluRay":             "1080p",
		"Serie.S01E02.German.1080i50.HDTV.x264":                "1080p",
		"Serie S01E02 German 1080 p":                           "1080p",
		"Serie.S01E02.German.720pHD.x264":                      "720p",
		"grp-serie-s01e02-720":                                 "720p",
		"Der.Film.2012.German.BDRip.x264-GRP":                  "",
		"1080.Grad.German.2012.DVDRip.XviD-GRP":                "",
		"Autor - 720 Rezepte (epub)":                           "",
		"Der.Film.2012.German.DL.AC3.DVDRip.576p.x264.1080Fps": "576p",
	} {
		if got := Describe(name).Resolution; got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := Describe("Der.Film.2012.German.HDTV1080p.x264-GRP").Normalized(); got != "Der.Film.2012.GERMAN.1080p.HDTV.H.264-GRP" {
		t.Error(got)
	}
}

func TestFilesRevealTheResolution(t *testing.T) {
	plain := Describe("Der.Film.2012.German.BluRay.x264-GRP")
	if got := plain.Complete(nil, NFO{}, "sample.mkv", "grp-derfilm1080p.part01.rar").Resolution; got != "1080p" {
		t.Errorf("%q", got)
	}
	small := &media.Info{Width: 720, Height: 400} // the picture itself knows better
	if got := plain.Complete(small, NFO{}, "grp-derfilm-1080p.mkv").Resolution; got != "480p" {
		t.Errorf("%q", got)
	}
	if got := Describe("Autor - Rezepte (epub)").Complete(nil, NFO{}, "video.1080p.mkv").Resolution; got != "" {
		t.Errorf("%q", got)
	}
}

func TestSpellingsBecomeOne(t *testing.T) {
	want := "Der.lange.Weg.2012.GERMAN.1080p.WEB-DL.AC-3.5.1.H.264-GRP"
	for _, name := range []string{"Der.lange.Weg.2012.German.1080p.WEB-DL.DD5.1.H.264-GRP", "Der_lange_Weg_(2012)_[German]_[1080p]_WEBDL_AC3_5.1_x264-GRP",
		"Der lange Weg 2012 GERMAN 1080p WEB DL AC3 5.1 AVC-GRP"} {
		if got := Describe(name).Normalized(); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if a, b := Norm("Foo.2010.1080p.WEB-DL.H.264-GRP"), Norm("foo_2010_1080p_WEBDL_x264-grp"); a != b {
		t.Errorf("%q, %q", a, b)
	}
	if a, b := Norm("Foo 2010 1080p x264"), Norm("Foo 2010 720p x264"); a == b {
		t.Error("different resolutions count as equal")
	}
	for word, want := range map[string]string{"x264": "h264", "WEBDL": "webdl", "4k": "2160p", "deutsch": "german deutsch ger", "Blu-Ray": "bluray", "web": "", "debian": "", "de": ""} {
		if got := strings.Join(Synonyms(word), " "); got != want {
			t.Errorf("%s: %q", word, got)
		}
	}
}

func TestBetterQualityScoresHigher(t *testing.T) {
	names := []string{"Film 2010 HDCAM x264", "Film 2010 DVDRip XviD", "Film 2010 720p HDTV x264", "Film 2010 1080p WEB-DL H.264 AAC",
		"Film 2010 2160p BluRay HDR HEVC TrueHD"}
	for i := range names[1:] {
		if Describe(names[i]).Quality() >= Describe(names[i+1]).Quality() {
			t.Errorf("%s ≥ %s", names[i], names[i+1])
		}
	}
}

func TestNFO(t *testing.T) {
	n := ReadNFO(`
▒▒░  Release Name ....: Sintel.2010.German.1080p.WEB-DL.H.264-DEMO   │
│    Laufzeit ........: 1h 14 min                                    │
│    Sprache .........: Deutsch AC3 5.1, Englisch                    │
│    http://www.imdb.com/title/tt1727587/                            │
│    https://www.themoviedb.org/movie/45745-sintel                   │`)
	want := NFO{Name: "Sintel.2010.German.1080p.WEB-DL.H.264-DEMO", IMDb: "tt1727587", TMDB: 45745, Minutes: 74, Languages: []string{"de", "en"}}
	if !reflect.DeepEqual(n, want) {
		t.Errorf("%+v", n)
	}
	n = ReadNFO("presents\n\nFreifunk.Doku.S01E03.720p.WEB.h264-GRP\nruntime: 00:44:10\nhttps://thetvdb.com/?tab=series&id=123456\nhttps://www.tvmaze.com/shows/77/x")
	if n.Name != "Freifunk.Doku.S01E03.720p.WEB.h264-GRP" || n.TVDB != 123456 || n.TVmaze != 77 || !n.Series || n.Minutes != 44 {
		t.Errorf("%+v", n)
	}
	if n := ReadNFO("Just a greeting, release: see below"); n.Name != "see below" && n.Name != "" {
		t.Errorf("%+v", n)
	}
}

func TestBestName(t *testing.T) {
	cases := []struct {
		want  string
		names []string
	}{
		{"Sintel.2010.1080p.WEB-DL-GRP", []string{"a8f3c0d19e77b2aa4410.rar", "video.mkv", "Sintel.2010.1080p.WEB-DL-GRP/sintel-1080p.mkv", "Sintel.2010.1080p.WEB-DL-GRP.part01.rar"}},
		{"debian-12.9-amd64", []string{"cd1.iso", "debian-12.9-amd64.iso"}},
		{"", []string{"sample.mkv", "xK9dQ2mZ7tLp4.mkv", "01.mp3", ""}},
	}
	for _, c := range cases {
		var candidates []Candidate
		for _, name := range c.names {
			candidates = append(candidates, Candidate{name, "archive"})
		}
		if got := BestName(candidates).Name; got != c.want {
			t.Errorf("%q: %q instead of %q", c.names, got, c.want)
		}
	}
}

func TestJudge(t *testing.T) {
	const big = 9e9
	rar := []string{"x.part1.rar"}
	hd := &media.Info{Seconds: 3600, Width: 1920, Height: 804}
	cases := map[string]struct {
		Evidence
		want int
	}{
		"archive with par2":             {Evidence{Name: "debian-12", Files: []string{"debian.part1.rar", "debian.par2"}, Size: big}, 0},
		"split image":                   {Evidence{Name: "ubuntu", Files: []string{"ubuntu.iso.001", "ubuntu.iso.002"}, Size: big}, 0},
		"only accompanying files":       {Evidence{Name: "debian-12", Files: []string{"debian.par2", "debian.vol0+1.par2", "debian.nfo"}, Size: big}, NoPayload},
		"pictures":                      {Evidence{Name: "Urlaub", Files: []string{"01.jpg", "02.jpg"}, Size: big}, 0},
		"open program":                  {Evidence{Name: "Setup Tool", Files: []string{"setup.exe"}, Size: big}, 0},
		"program, manual":               {Evidence{Name: "Setup Tool", Files: rar, Contents: []string{"setup.exe", "handbuch.pdf"}, Size: big}, 0},
		"game with films":               {Evidence{Name: "Free Game", Files: rar, Contents: []string{"game.exe", "intro.mp4", "data.bin"}, Size: big}, 0},
		"program instead of film":       {Evidence{Name: "Film 1080p", Files: []string{"film.1080p.exe"}, Size: big}, Suspicious},
		"in the archive":                {Evidence{Name: "Film 1080p", Files: rar, Contents: []string{"film.exe"}, Size: big}, Suspicious},
		"player next to a clip":         {Evidence{Name: "Urlaub in German", Files: rar, Contents: []string{"01.jpg", "Vlc Mp4 Video Player 3.0.18.exe"}, Size: big}, Suspicious},
		"a real player":                 {Evidence{Name: "VLC Media Player 3", Files: rar, Contents: []string{"vlc player.exe"}, Size: big}, 0},
		"double extension":              {Evidence{Name: "Book", Files: []string{"book.pdf   .exe"}, Size: big}, Suspicious},
		"always harmful":                {Evidence{Name: "Music", Files: []string{"music.hta"}, Size: big}, Suspicious},
		"reversed name":                 {Evidence{Name: "Film", Files: rar, Contents: []string{"film\u202evkm.exe"}, Size: big}, Suspicious},
		"advertising of a website":      {Evidence{Name: "Film 1080p", Files: rar, Contents: []string{"film.mkv", "www.example.com"}, Size: big}, 0},
		"password bait":                 {Evidence{Name: "Film 1080p", Files: rar, Contents: []string{"film.rar", "Password.txt"}, Size: big}, Bait},
		"codec bait":                    {Evidence{Name: "Film 1080p", Files: rar, Contents: []string{"film.avi", "get codec here.url"}, Size: big}, Bait},
		"password in a book":            {Evidence{Name: "Password Security", Files: []string{"password security.pdf"}, Size: big}, 0},
		"too small":                     {Evidence{Name: "Film 1080p", Files: rar, Size: 5e6}, Implausible},
		"bit rate too low":              {Evidence{Name: "Film 1080p", Files: rar, Size: 100e6, Media: hd}, Implausible},
		"bit rate according to the NFO": {Evidence{Name: "Film 1080p", Files: rar, Size: 100e6, Minutes: 60}, Implausible},
		"short but dense":               {Evidence{Name: "Kurzfilm 1080p", Files: rar, Size: 30e6, Media: &media.Info{Seconds: 60, Width: 1920, Height: 1080}}, 0},
		"slightly shorter":              {Evidence{Name: "Film 1080p", Files: rar, Size: big, Minutes: 120, Media: hd}, 0},
		"trailer instead of film":       {Evidence{Name: "Film 1080p", Files: rar, Size: big, Minutes: 120, Media: &media.Info{Seconds: 90, Width: 1920, Height: 1080}}, Implausible},
		"whole season":                  {Evidence{Name: "Serie S01 1080p", Files: rar, Size: 50e6, Minutes: 45}, 0},
		"widescreen":                    {Evidence{Name: "Film 1080p", Files: rar, Size: big, Media: hd}, 0},
		"projected":                     {Evidence{Name: "Film 2160p", Files: rar, Size: big, Media: &media.Info{Seconds: 3600, Width: 1280, Height: 720}}, Mislabeled},
	}
	for name, c := range cases {
		c.Described = Describe(c.Name)
		got, notes := Judge(c.Evidence)
		if got != c.want {
			t.Errorf("%s: %b instead of %b (%v)", name, got, c.want, notes)
		}
		for _, note := range notes {
			if text := note.In("en"); text == "" || strings.ContainsAny(text, "{}") {
				t.Errorf("%s: %q", name, text)
			}
		}
	}
}

func FuzzDescribe(f *testing.F) {
	f.Add("Big.Buck.Bunny.2008.S01E02.German.1080p.WEB-DL.DD5.1.H.264-GRP", "tvdb: 1234\nrelease: x.y.z")
	f.Fuzz(func(_ *testing.T, name, text string) {
		a := Describe(name)
		a.Normalized()
		a.Quality()
		Norm(name)
		ReadNFO(text)
		BestName([]Candidate{{name, ""}, {text, ""}})
	})
}

func BenchmarkDescribe(b *testing.B) {
	for b.Loop() {
		Describe("Der.lange.Weg.2012.German.DL.DTS.1080p.BluRay.x264-GRP")
	}
}

func TestTagsMatchWhatPeopleType(t *testing.T) {
	a := Describe("Freie.Doku.2023.German.DL.2160p.UHD.BluRay.TrueHD.x265-XYZ")
	for name, spelling := range map[string]string{"language": "Deutsch", "resolution": "4K", "source": "blu-ray", "codec": "hevc", "audio": "truehd", "release_group": "xyz"} {
		if tag := Tag(name, spelling); tag == "" || !slices.Contains(a.Tags(), tag) {
			t.Errorf("%s=%s becomes %q, available is %q", name, spelling, tag, a.Tags())
		}
	}
	for _, wrong := range [][2]string{{"language", "klingon"}, {"resolution", "bluray"}, {"source", "4k"}, {"color", "red"}, {"source", ""}, {"release_group", ""}} {
		if tag := Tag(wrong[0], wrong[1]); tag != "" {
			t.Errorf("%q yields %q", wrong, tag)
		}
	}
	for _, facet := range Facets { // every value on offer has to work
		for _, value := range facet.Values {
			if Tag(facet.Name, value.Value) != facet.Name+":"+value.Value || Tag(facet.Name, value.Label) == "" {
				t.Errorf("%s: %+v", facet.Name, value)
			}
		}
	}
}
