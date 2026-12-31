package parse

import "testing"

func TestSeriesFilmsAndSport(t *testing.T) {
	for _, c := range []struct {
		name, group, content string
		film                 bool
		want                 int
	}{
		{"Beispiel Z (1989) E01-E20 (German)", "alt.binaries.x", "Beispiel Z - S01E01 - Anfang.mkv", false, 5000},
		{"Beispiel Z (1989) Reupp 3 Folgen (German)", "alt.binaries.x", "Beispiel Z - S02E10 - Mitte.mkv", false, 5000},
		{"Beispiel (2011) komplett - Ger Jpn By Somebody H265 1080p", "alt.binaries.x", "Beispiel (2011)/S00_E01.mkv", false, 5040},
		{"Der.Weg.2010.German.1080p.BluRay.x264-GRP", "alt.binaries.x", "Sample/grp-other.s01e02.sample.mkv", false, 2040},
		{"Der.Weg.2010.German.1080p.BluRay.x264-GRP", "alt.binaries.x", "grp-weg.mkv", false, 2040},
		{"Beispiel Die Serie (2023) German 2160p", "alt.binaries.x", "", false, 5045},
		{"Der.Weg.German.DL.1080p.BluRay.x264-GRP", "alt.binaries.hdtv.german", "", false, 2040},
		{"Der.Weg.German.1080p.WEB.x264-GRP", "alt.binaries.hdtv.german", "", false, 5040},
		{"Der.Weg.German.1080p.WEB.x264-GRP", "alt.binaries.hdtv.german", "", true, 2040},
		{"Tiere.der.Nacht.German.DOKU.720p.BluRay.x264-GRP", "alt.binaries.hdtv.german", "", false, 5040},
		{"Tiere.der.Nacht.GERMAN.DOKU.720p.HDTV.x264-GRP", "alt.binaries.x", "", true, 5040},
		{"Tiere.der.Nacht.2009.GERMAN.DOKU.720p.HDTV.x264-GRP", "alt.binaries.x", "", false, 2040},
		{"Fussball.1.Bundesliga.2011-2012.18.Spieltag.A.vs.B.GERMAN.720p.HDTV.x264-GRP", "alt.binaries.x", "", false, 5060},
		{"Formel 1 (2026) Grosser Preis von China mp4 720p", "alt.binaries.x", "", false, 5060},
		{"Das.Team.der.Bundesliga.German.DOKU.1080p.HDTV.x264-GRP", "alt.binaries.x", "", false, 5040},
		{"WWE.Beispiel.S01E02.German.720p.WEB.x264-GRP", "alt.binaries.x", "", false, 5040},
	} {
		e := Evidence{Name: c.name, Described: Describe(c.name), Groups: []string{c.group}, Files: []string{"x.part1.rar"}, Film: c.film}
		if c.content != "" {
			e.Contents = []string{c.content}
		}
		if got := Categorize(e); got != c.want {
			t.Errorf("%s: %d, not %d", c.name, got, c.want)
		}
	}
	if a := Describe("Beispiel Z (1989) E21-E40 (German)"); a.Title != "Beispiel Z" || a.Year != 1989 || a.Episode != 21 || a.LastEpisode != 40 {
		t.Errorf("%+v", a)
	}
}
