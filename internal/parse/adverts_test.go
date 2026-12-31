package parse

import "testing"

func TestAdvertsAreNotPartOfTheName(t *testing.T) {
	const film = "Der.lange.Weg.German.2010.DVDRip.XviD-GRP"
	for text, want := range map[string]string{
		"<" + film + ">": film,
		">forum.example.org< " + film + " <news.example.com>":                  film,
		">forum-of-usenet.org>" + film + "<HAVE FUN>":                          film,
		">" + film + "<>forum-of-usenet.org<Example.com>":                      film,
		film + ">forum-of-usenet.org<Sponsored by Example":                     film,
		"(¯?»[!]«¶® _www.example.info_®¶»[!]«?¯by http://example.eu ) " + film: film,
		"<<<some-forum.info>>> Hustensaft <<<Powered by https://example.com><": "Hustensaft",
		"[www.example.org] " + film:                                            film,
		"[www.example.org]":                                                    "[www.example.org]",
		"Uploader.Presents-" + film:                                            film,
		"ID - 1273810493 - " + film:                                            film,
		"ID -1273780142 - " + film:                                             film,
		"<kere.example.org> - ID - 1273810493 - " + film:                       film,
		"Gate 2 - ID - 1332732740 - " + film:                                   film,
		"Gate 2 - powerd by example.com ID - 1335129392 - " + film:             film,
		"ID - 1291715534 - " + film + " [ich for example-4all.info]-[ich123]":  film,
		film + " [Happy Birthday]-[9 years]-[ich for example.info]-[ich12]":    film,
		film + " [1080p] [example.info]":                                       film + " [1080p] [example.info]",
		film + " [Share-Bot]":                                                  film + " [Share-Bot]",
		"ID - 2021 - Der Film":                                                 "ID - 2021 - Der Film",
		film + ".part07.rar":                                                   film,
		film:                                                                   film,
		"Der Weg (German) [2010]":                                              "Der Weg (German) [2010]",
		"Liebe <3 in Berlin":                                                   "Liebe <3 in Berlin",
	} {
		if got := ChooseName(text, ""); got != want {
			t.Errorf("%s: %q", text, got)
		}
	}
}

func TestCreditIsNotTheName(t *testing.T) {
	for _, c := range [][3]string{
		{"Earth (2025)_E04 (German)", "Dup By Somebody 1080p AV1 SDR", "Earth (2025)_E04 (German) - Dup By Somebody 1080p AV1 SDR"},
		{"Serie (1986) - S01 E14-27", "(German) Ger Jpn By Somebody H265 1080p", "Serie (1986) - S01 E14-27 - (German) Ger Jpn By Somebody H265 1080p"},
		{"", "Dup By Somebody 1080p", "Dup By Somebody 1080p"},
		{"Filme", "Step By Step 1991 German 1080p", "Step By Step 1991 German 1080p"},
	} {
		if got := ChooseName(c[0], c[1]); got != c[2] {
			t.Errorf("%q", got)
		}
	}
}

func TestOnlyAnAdvert(t *testing.T) {
	for _, text := range []string{
		">>>Somebody for Usenet-Example.info and Powered by Example.com<<<", "partner of www.example.info", "<TOWN><www.town.ag > <partner of www.example.info >",
		"< TOWN >< www.usenet-town.com >[sponsored by www.example.com ]", "....::::www.example.info::::....", "> Usenet-Example.online >>> No.1 NZB source<<<<",
		"(ABC) - Usenet-Some-Boys powered by SomeUsenet.", "www.example.com [Sponsored by Somenews]", "<example.org> - ID - 1321267392",
	} {
		if !Advert(text, "") || ChooseName(text, "Der.Weg.2010.German.720p.x264-GRP") != "Der.Weg.2010.German.720p.x264-GRP" {
			t.Errorf("%q is an advertisement", text)
		}
	}
	for _, text := range []string{
		"", "Hustensaft", "Stand.by.me", "Talk.to.me", "Alles.in.Ordnung", "Hustensaft www.example.org", "<<<some-forum.info>>> Hustensaft <<<Powered by https://example.com><",
		"1984 [www.example.org]", "{for.example.info} ->>Der.Weg.German.1080p.BluRay.x264-GRP<<-", "Uploader.Presents-Der.Weg.2010", "Usenet", "Film (2010)",
	} {
		if Advert(text, "") {
			t.Errorf("%q is no advertisement", text)
		}
	}
	const nickname = "<<<example.info>>> Hustensaft <<<Powered by https://example.com>< >< 03/24 >< >"
	if !Advert(nickname, "Der.Weg.2010.German.720p.x264-GRP") || Advert(nickname, "x7Yq") || Advert(nickname, "grp-saft") {
		t.Error("the file name decides")
	}
}
