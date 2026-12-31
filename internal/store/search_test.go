package store

import (
	"encoding/xml"
	"slices"
	"strings"
	"testing"

	"newzdex/internal/fakes"
)

func TestSearchSyntax(t *testing.T) {
	s := open(t)
	for _, name := range []string{"Debian.12.netinst.rar", "Debian.12.live.rar", "Käse_Übersicht.rar"} {
		s.add(t, fakes.Upload("", []string{name}, 2, 0)...)
	}
	cases := map[string][]string{
		"debian": {"Debian.12.live", "Debian.12.netinst"}, "deb live": {"Debian.12.live"},
		"debian -netinst": {"Debian.12.live"}, "kase ubersicht": {"Käse_Übersicht"}, "KÄSE": {"Käse_Übersicht"},
		"debian windows": nil, "***": nil, "-": nil, "-live": {"Debian.12.netinst", "Käse_Übersicht"}, "-debian -kase": nil,
		"debian - live": {"Debian.12.live"}, "12-live": {"Debian.12.live"}, "debian -12-live": {"Debian.12.netinst"},
	}
	for text, want := range cases {
		got := names(s.find(t, Query{Text: text, Sort: "name", Ascending: true}))
		if !slices.Equal(got, want) {
			t.Errorf("%q finds %q instead of %q", text, got, want)
		}
	}
	for _, nasty := range []string{`"`, `' OR 1=1 --`, "AND (", "*", "name:x", "NEAR(", "-", "\x00", `a"b`, "a AND"} {
		s.find(t, Query{Text: nasty}) // must not fail
	}
}

func TestFiltersAndPaging(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", []string{"debian-12-amd64.iso.001"}, 4, 0)...)
	s.add(t, fakes.Upload("Freifunk Doku S01E03", fakes.Volumes("doku", 1), 2, 5*24*3600e9)...)
	cases := []struct {
		query Query
		want  int
	}{
		{Query{}, 2}, {Query{Categories: []int{5000}}, 1}, {Query{Categories: []int{5030}}, 0},
		{Query{Categories: []int{4020, 5000}}, 2}, {Query{MaxAgeDays: 2}, 1}, {Query{MinSize: 2_000_000}, 1},
		{Query{MaxSize: 2_000_000}, 1}, {Query{Group: "alt.other"}, 0}, {Query{Limit: 1, Offset: 1}, 1}, {Query{Offset: 9}, 0},
	}
	for _, c := range cases {
		if got := len(s.find(t, c.query)); got != c.want {
			t.Errorf("%+v: %d results instead of %d", c.query, got, c.want)
		}
	}
}

func TestNZB(t *testing.T) {
	s := open(t)
	posts := fakes.Upload("Böse <Titel> & ]]>", []string{`a'b.rar`, "a'b.par2"}, 12, 0)
	for i := range posts {
		posts[i].MessageID = strings.Repeat("x", i+1) + "&<@example.org"
	}
	slices.Reverse(posts) // the order of arrival must not matter
	s.add(t, posts...)
	var out strings.Builder
	check(t, s.WriteNZB(&out, one(t, s.find(t, Query{}))))

	var nzb struct {
		Files []struct {
			Subject  string   `xml:"subject,attr"`
			Poster   string   `xml:"poster,attr"`
			Groups   []string `xml:"groups>group"`
			Segments []struct {
				Number int    `xml:"number,attr"`
				Bytes  int    `xml:"bytes,attr"`
				ID     string `xml:",chardata"`
			} `xml:"segments>segment"`
		} `xml:"file"`
	}
	check(t, xml.Unmarshal([]byte(out.String()), &nzb))
	if len(nzb.Files) != 2 || len(nzb.Files[0].Segments) != 12 || nzb.Files[0].Groups[0] != testGroup {
		t.Fatalf("%+v", nzb)
	}
	if want := `Böse <Titel> & ]]> [1/2] - "a'b.rar" yEnc (1/12)`; nzb.Files[0].Subject != want {
		t.Errorf("%s", nzb.Files[0].Subject)
	}
	for i, segment := range nzb.Files[0].Segments {
		if segment.Number != i+1 || segment.ID != strings.Repeat("x", i+1)+"&<@example.org" || segment.Bytes != 750_000 {
			t.Errorf("segment %d: %+v", i, segment)
		}
	}
}

func TestStats(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 0)...)
	s.add(t, fakes.Upload("", []string{"fedora-40.rar"}, 9, 0)[:2]...)
	stats, err := s.Stats()
	check(t, err)
	if stats.Releases != 1 || stats.Junk != 1 || stats.Reasons["incomplete"] != 1 || stats.Size != 9*750_000 || stats.Headers != 11 {
		t.Errorf("%+v", stats)
	}
}
