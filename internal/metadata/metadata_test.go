package metadata

import (
	"slices"
	"strings"
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
	"newzdex/internal/testdb"
)

var films = []fakes.Film{
	{ID: 1, Name: "Der lange Weg", Original: "The Long Road", Year: 2012, IMDb: "tt0000001", Minutes: 100},
	{ID: 2, Name: "Der lange Weg", Original: "The Long Road", Year: 1974, IMDb: "tt0000002", Minutes: 90},
	{ID: 3, Series: true, Name: "Freifunk-Doku", Year: 2020, IMDb: "tt0000003", TVDB: 77, Minutes: 45},
}

type fixture struct {
	*testing.T
	*fakes.FilmDatabase
	db       *store.Store
	resolver *Resolver
}

func setup(t *testing.T, key string, releases ...string) *fixture {
	db, err := store.Open(testdb.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	server := fakes.NewFilmDatabase(films...)
	t.Cleanup(func() { server.Close(); db.Close() })
	f := &fixture{t, server, db, New(db)}
	f.resolver.UseServers(server.URL+"/tmdb", server.URL+"/tvmaze")
	f.check(db.SaveMetadata(store.Metadata{Enabled: true, TMDBKey: key}))
	f.check(db.AddGroup(store.GroupChoice{Name: "alt.binaries.test"}))
	var articles []nntp.Article
	for i, name := range releases {
		for _, p := range fakes.Upload(name, fakes.Volumes("file"+string(rune('a'+i)), 1), 200, 0) {
			articles = append(articles, nntp.Article{Subject: p.Subject, Poster: "a@example.org", Date: time.Now().Unix(), MessageID: p.Subject, Size: 7_500_000})
		}
	}
	_, err = db.Ingest("alt.binaries.test", store.Mark{}, articles)
	f.check(err)
	return f
}

func (f *fixture) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f *fixture) update() {
	f.Helper()
	f.check(f.resolver.Update(f.Context(), func(_, _ int64) {}))
}

func (f *fixture) title(text string) *store.Title {
	f.Helper()
	_, list, err := f.db.Search(store.Query{Text: text, Limit: 1})
	f.check(err)
	if len(list) == 0 {
		f.Fatalf("%s is missing", text)
	}
	return list[0].Title
}

func TestMoviesNeedNameAndYear(t *testing.T) {
	f := setup(t, "key", "Der.lange.Weg.2012.German.1080p.BluRay.x264-A", "The.Long.Road.1974.1080p.BluRay.x264-B", "Der.lange.Weg.1999.1080p.BluRay.x264-C")
	f.update()
	if title := f.title("weg 2012"); title == nil || title.IMDb != "tt0000001" || title.TMDB != 1 || title.Minutes != 100 {
		t.Errorf("%+v", title)
	}
	if title := f.title("road 1974"); title == nil || title.IMDb != "tt0000002" {
		t.Errorf("original title: %+v", title)
	}
	if title := f.title("weg 1999"); title != nil {
		t.Errorf("matched the wrong year: %+v", title)
	}
	f.Requests()
	f.update()
	if requests := f.Requests(); len(requests) != 0 {
		t.Errorf("asked again: %q", requests)
	}
}

func TestUmlautsAreFound(t *testing.T) {
	f := setup(t, "key", "Ueberleben.in.Muenchen.2005.German.1080p.BluRay.x264-A")
	f.Films = append(f.Films, fakes.Film{ID: 4, Name: "Überleben in München", Original: "Munich", Year: 2005, IMDb: "tt0000004"})
	f.update()
	if title := f.title("muenchen"); title == nil || title.IMDb != "tt0000004" {
		t.Errorf("%+v", title)
	}
	for name, want := range map[string]string{"Der Koenig der Loewen": "der könig der löwen", "Haeuser am Fluss": "häuser am fluss",
		"Aerger": "ärger", "Das Boese Duell": "das böse duell", "Michael Mueller haelt": "michael müller hält", "Joe und Phoebe": "Joe und Phoebe", "Neue Abenteuer": "Neue Abenteuer", "Queen": "Queen", "Die Frauen": "Die Frauen"} {
		if got := withUmlauts(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func (f *fixture) release(text string) store.Release {
	f.Helper()
	_, list, err := f.db.Search(store.Query{Text: text, Limit: 1})
	f.check(err)
	if len(list) == 0 {
		f.Fatalf("%s is missing", text)
	}
	return list[0]
}

func TestTheDatabaseDecidesWhetherItIsTheLanguage(t *testing.T) {
	f := setup(t, "key", "The.Good.German.2006.1080p.BluRay.x264-A", "Accidents.Happen.UNCUT.German.2009.720p.BluRay.x264-B",
		"Nie.Gehoert.German.2010.720p.BluRay.x264-C", "German.Angst.German.2015.720p.BluRay.x264-D")
	f.Films = []fakes.Film{{ID: 1, Name: "The Good German - In den Ruinen von Berlin", Original: "The Good German", Year: 2006, IMDb: "tt0000001"},
		{ID: 2, Name: "Accidents Happen", Year: 2009, IMDb: "tt0000002"}, {ID: 3, Name: "German Angst", Year: 2015, IMDb: "tt0000003"}}
	check := func(when string, want map[string][2]string) {
		t.Helper()
		for text, w := range want {
			if a := f.release(text).Attributes; a.Title != w[0] || strings.Join(a.Languages, ",") != w[1] {
				t.Errorf("%s: %q %q", when, a.Title, a.Languages)
			}
		}
	}
	check("before", map[string][2]string{"accidents": {"Accidents Happen UNCUT German", "de"}, "gehoert": {"Nie Gehoert German", "de"}})
	after := map[string][2]string{"good": {"The Good German", ""}, "accidents": {"Accidents Happen", "de"}, "gehoert": {"Nie Gehoert", "de"}, "angst": {"German Angst", "de"}}
	f.update()
	check("after", after)
	f.Requests()
	f.update()
	if requests := f.Requests(); len(requests) != 0 {
		t.Errorf("asked again: %q", requests)
	}
	check("again", after)
}

func TestTheDatabaseDecidesWhetherItIsAnEpisode(t *testing.T) {
	f := setup(t, "key", "Ghiblies.Episode.2.German.1080p.BluRay.x264-A", "Ghiblies.Episode.3.German.1080p.BluRay.x264-A",
		"Eine.Serie.Episode.5.German.1080p.WEB.x264-B")
	f.Films = []fakes.Film{{ID: 1, Name: "Ghiblies: Episode 2", Year: 2002, IMDb: "tt0000001"}, {ID: 2, Series: true, Name: "Eine Serie", Year: 2020, IMDb: "tt0000002", TVDB: 77}}
	for _, text := range []string{"ghiblies 1080p a", "serie"} {
		if !f.release(text).Attributes.Series() {
			t.Errorf("%s: a film before anybody has looked", text)
		}
	}
	for range 3 { // an episode moves on to the key of its series, after that nothing changes any more
		f.update()
	}
	f.Requests()
	f.update()
	if requests := f.Requests(); len(requests) != 0 {
		t.Errorf("asked again: %q", requests)
	}
	film, other, series := f.release("ghiblies \"episode 2\""), f.release("ghiblies \"episode 3\""), f.release("serie")
	if a := film.Attributes; a.Series() || a.Title != "Ghiblies Episode 2" || film.Category/1000 != 2 || film.Title == nil || film.Title.IMDb != "tt0000001" {
		t.Errorf("film: %+v %d %+v", a, film.Category, film.Title)
	}
	if a := other.Attributes; a.Episode != 3 || a.Title != "Ghiblies" || other.Title != nil {
		t.Errorf("no such film: %+v %+v", a, other.Title)
	}
	if a := series.Attributes; a.Episode != 5 || a.Title != "Eine Serie" || series.Category/1000 != 5 || series.Title == nil || series.Title.TVDB != 77 {
		t.Errorf("series: %+v %d %+v", a, series.Category, series.Title)
	}
	for source, want := range map[string]int{"imdb:tt0000001": 1, "tvdb:77": 1} {
		name, id, _ := strings.Cut(source, ":")
		keys, err := f.resolver.Keys(t.Context(), name, name == "tvdb", id)
		f.check(err)
		if _, list, err := f.db.Search(store.Query{Titles: keys, Limit: 5}); err != nil || len(list) != want {
			t.Errorf("%s: %d releases, %v", source, len(list), err)
		}
	}
}

func TestLanguageInTheTitle(t *testing.T) {
	f := setup(t, "key", "Titanic.German.1997.1080p.BluRay.x264-A", "Stromberg.German.S01E01.720p.HDTV.x264-B", "Caligula.UNCUT.GERMAN.1979.720p.BluRay.x264-C",
		"The.Good.German.2006.1080p.BluRay.x264-D", "The.Bad.German.2006.1080p.BluRay.x264-E")
	f.Films = []fakes.Film{{ID: 1, Name: "Titanic", Year: 1997, IMDb: "tt0000001"}, {ID: 2, Series: true, Name: "Stromberg", Year: 2004, IMDb: "tt0000002"},
		{ID: 3, Name: "Caligula", Year: 1979, IMDb: "tt0000003"}, {ID: 4, Name: "The Good", Year: 2006, IMDb: "tt0000004"},
		{ID: 5, Name: "The Good German", Year: 2006, IMDb: "tt0000005"}, {ID: 6, Name: "The Bad", Year: 2010, IMDb: "tt0000006"}}
	f.update()
	for text, want := range map[string]string{"titanic": "tt0000001", "stromberg": "tt0000002", "caligula": "tt0000003", "good": "tt0000005", "bad": ""} {
		got := ""
		if title := f.title(text); title != nil {
			got = title.IMDb
		}
		if got != want {
			t.Errorf("%s: %q instead of %q", text, got, want)
		}
	}
	keys, err := f.resolver.Keys(t.Context(), "imdb", false, "tt0000001") // this is how programs ask
	f.check(err)
	if total, _, err := f.db.Search(store.Query{Titles: keys, Limit: 1}); err != nil || total != 1 {
		t.Errorf("%d results with %q, %v", total, keys, err)
	}
}

func TestSeriesWorkWithoutKey(t *testing.T) {
	f := setup(t, "", "Freifunk.Doku.S01E03.720p.WEB.h264-A", "Der.lange.Weg.2012.1080p.BluRay.x264-B")
	f.update()
	if title := f.title("freifunk"); title == nil || title.TVDB != 77 || title.TVmaze != 1003 || !title.Series {
		t.Errorf("%+v", title)
	}
	if slices.ContainsFunc(f.Requests(), func(path string) bool { return strings.HasPrefix(path, "/tmdb") }) {
		t.Error("asked TMDB without a key")
	}
}

func TestKeysAreLookedUpOnDemand(t *testing.T) {
	for _, key := range []string{"", "key"} {
		f := setup(t, key, "Freifunk.Doku.S01E03.720p.WEB.h264-A")
		for range 2 {
			keys, err := f.resolver.Keys(t.Context(), "tvdb", true, "77")
			f.check(err)
			total, _, err := f.db.Search(store.Query{Titles: keys, Limit: 1})
			f.check(err)
			if total != 1 {
				t.Errorf("key %q: %d results with %q", key, total, keys)
			}
		}
		before := len(f.Requests())
		for range 2 { // a failure is remembered as well
			_, err := f.resolver.Keys(t.Context(), "tvdb", true, "999")
			f.check(err)
		}
		if after := len(f.Requests()); before > 3 || after > 2 {
			t.Errorf("key %q: %d and %d requests", key, before, after)
		}
	}
}

func TestRateLimitIsRespected(t *testing.T) {
	f := setup(t, "key")
	f.resolver.tvmaze.every = 30 * time.Millisecond
	start := time.Now()
	for range 4 {
		f.check(f.resolver.Test(t.Context(), ""))
	}
	if passed := time.Since(start); passed < 90*time.Millisecond {
		t.Errorf("four requests in %s", passed)
	}
}

func TestProblemsDoNotLeakTheKey(t *testing.T) {
	f := setup(t, "wrong", "Der.lange.Weg.2012.1080p.BluRay.x264-B")
	if err := f.resolver.Test(t.Context(), "wrong"); err != errKey {
		t.Error(err)
	}
	f.Server.Close()
	err := f.resolver.Update(t.Context(), func(_, _ int64) {})
	if err == nil || strings.Contains(err.Error(), "wrong") {
		t.Errorf("%v", err)
	}
	if title := f.title("weg"); title != nil {
		t.Error("failure counts as a result")
	}
}
