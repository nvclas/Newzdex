package server

import (
	"encoding/json"
	"encoding/xml"
	"net/url"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/store"
)

type feed struct {
	XMLName     xml.Name
	Code        string `xml:"code,attr"`
	Description string `xml:"description,attr"`
	Response    struct {
		Total int `xml:"total,attr"`
	} `xml:"channel>response"`
	Items []struct {
		Title     string `xml:"title"`
		GUID      string `xml:"guid"`
		Enclosure struct {
			URL    string `xml:"url,attr"`
			Length int64  `xml:"length,attr"`
			Type   string `xml:"type,attr"`
		} `xml:"enclosure"`
		Attributes []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"http://www.newznab.com/DTD/2010/feeds/attributes/ attr"`
	} `xml:"channel>item"`
}

func (f *fixture) newznab(params string) (result feed) {
	f.Helper()
	response, raw := f.browser().send("GET", "/api?"+params, nil)
	if response.StatusCode != 200 {
		f.Fatalf("%s: status %d", params, response.StatusCode)
	}
	f.check(xml.Unmarshal(raw, &result))
	return result
}

func startWithKey(t *testing.T) (*fixture, string) {
	f := start(t)
	f.admin()
	f.fill()
	key, err := f.store.CreateAPIKey(1, "Prowlarr", false)
	f.check(err)
	return f, "&apikey=" + key
}

func TestNewznabSearch(t *testing.T) {
	f, key := startWithKey(t)
	cases := map[string][]string{
		"t=search":                                   {"debian-12-amd64", "Freifunk Doku S01E03"},
		"t=search&q=debian":                          {"debian-12-amd64"},
		"t=tvsearch&q=freifunk&season=1&ep=3":        {"Freifunk Doku S01E03"},
		"t=tvsearch&q=freifunk&season=S01":           {"Freifunk Doku S01E03"},
		"t=tvsearch&q=freifunk&season=2":             nil,
		"t=search&cat=5000,5040":                     {"Freifunk Doku S01E03"},
		"t=search&maxage=2":                          {"debian-12-amd64"},
		"t=search&limit=1&offset=1":                  {"Freifunk Doku S01E03"},
		"t=movie&q=does-not-exist":                   nil,
		"t=tvsearch&tvdbid=5&q=freifunk&season":      {"Freifunk Doku S01E03"},
		"t=tvsearch&tvdbid=5":                        nil,
		"t=tvsearch&q=freifunk&season=2026&ep=12/27": nil,
	}
	for params, want := range cases {
		var titles []string
		for _, item := range f.newznab(params + key).Items {
			titles = append(titles, item.Title)
		}
		if strings.Join(titles, "|") != strings.Join(want, "|") {
			t.Errorf("%s: %q instead of %q", params, titles, want)
		}
	}
}

func TestNewznabItemLeadsToNZB(t *testing.T) {
	f, key := startWithKey(t)
	result := f.newznab("t=search&q=debian" + key)
	item := result.Items[0]
	if result.Response.Total != 1 || item.Enclosure.Length != 6*750_000 || item.Enclosure.Type != "application/x-nzb" {
		t.Errorf("%+v", result)
	}
	attributes := map[string]string{}
	for _, a := range item.Attributes {
		attributes[a.Name] = a.Value // of several categories the more specific one wins
	}
	if attributes["category"] != "4020" || attributes["poster"] != "Anna & Bert <a@example.org>" || attributes["group"] != "alt.binaries.test" {
		t.Errorf("%v", attributes)
	}
	link, err := url.Parse(item.Enclosure.URL)
	f.check(err)
	response, raw := f.browser().send("GET", link.RequestURI(), nil)
	if got := response.Header.Get("Content-Disposition"); !strings.Contains(got, `filename="debian-12-amd64.nzb"`) {
		t.Error(got)
	}
	if strings.Count(string(raw), "<segment ") != 6 {
		t.Errorf("%s", raw)
	}
	if details := f.newznab("t=details&id=" + url.QueryEscape(item.GUID) + key); len(details.Items) != 1 {
		t.Error("details does not find the GUID")
	}
}

func TestNewznabErrors(t *testing.T) {
	f, key := startWithKey(t)
	cases := map[string]string{
		"t=search": "100", "t=search&apikey=wrong": "100", "x=1" + key: "200", "t=get" + key: "200",
		"t=search&limit=x" + key: "201", "t=search&cat=x" + key: "201", "t=tvsearch&rid=1" + key: "201", "t=movie&imdbid=x" + key: "201",
		"t=quatsch" + key: "202", "t=register" + key: "203", "t=getnfo&id=x" + key: "300", "t=get&id=x" + key: "300",
	}
	for params, code := range cases {
		if got := f.newznab(params); got.XMLName.Local != "error" || got.Code != code {
			t.Errorf("%s: %s %s instead of %s", params, got.XMLName.Local, got.Code, code)
		}
	}
	general := f.store.Settings().General
	general.RequestsPerMinute = 3
	f.check(f.store.SaveGeneral(general))
	if got := f.newznab("t=search" + key); got.Code != "500" {
		t.Errorf("limit has no effect: %+v", got)
	}
}

func TestNewznabCapsAndJSON(t *testing.T) {
	f, key := startWithKey(t)
	_, raw := f.browser().send("GET", "/api?t=caps", nil) // works without a key
	for _, part := range []string{`<tv-search available="yes" supportedParams="q,season,ep">`, `<category id="5000" name="TV">`, `<subcat id="5040" name="HD">`} {
		if !strings.Contains(string(raw), part) {
			t.Errorf("%s is missing in %s", part, raw)
		}
	}
	var result struct {
		Channel struct {
			Response map[string]map[string]int
			Item     []struct{ Title string }
		}
	}
	_, raw = f.browser().send("GET", "/api?t=search&o=json"+key, nil)
	f.check(json.Unmarshal(raw, &result))
	if len(result.Channel.Item) != 2 || result.Channel.Response["@attributes"]["total"] != 2 {
		t.Errorf("%s", raw)
	}
}

func TestNewznabNFOAndPasswordAttribute(t *testing.T) {
	f, key := startWithKey(t)
	_, list, err := f.store.Search(store.Query{Text: "debian", Limit: 1})
	f.check(err)
	id := "&id=" + list[0].GUID
	if got := f.newznab("t=getnfo" + id + key); got.Code != "300" {
		t.Errorf("without NFO: %+v", got)
	}
	f.check(f.store.SaveCheck(list[0].ID, store.CheckResult{NFO: "┌ <Hello>"}, 0))
	if _, raw := f.browser().send("GET", "/api?t=getnfo&raw=1"+id+key, nil); string(raw) != "┌ <Hello>" {
		t.Errorf("%s", raw)
	}
	item := f.newznab("t=getnfo" + id + key).Items[0]
	found := false
	for _, a := range item.Attributes {
		found = found || a.Name == "password" && a.Value == "0"
	}
	if !found {
		t.Errorf("%+v", item)
	}
}

func TestNewznabSearchByID(t *testing.T) {
	f, key := startWithKey(t)
	films := fakes.NewFilmDatabase(fakes.Film{ID: 9, Series: true, Name: "Freifunk Doku", Year: 2020, IMDb: "tt0000009", TVDB: 77})
	defer films.Close()
	f.titles.UseServers(films.URL+"/tmdb", films.URL+"/tvmaze")
	_, raw := f.browser().send("GET", "/api?t=caps", nil)
	if strings.Contains(string(raw), "tvdbid") {
		t.Error("offers search by ID although the lookup is off")
	}
	f.check(f.store.SaveMetadata(store.Metadata{Enabled: true}))
	_, raw = f.browser().send("GET", "/api?t=caps", nil)
	if !strings.Contains(string(raw), `supportedParams="q,season,ep,tvdbid,tvmazeid,imdbid,tmdbid"`) {
		t.Errorf("%s", raw)
	}
	for params, want := range map[string]int{
		"t=tvsearch&tvdbid=77": 1, "t=tvsearch&tvdbid=77&season=1&ep=3": 1, "t=tvsearch&tvdbid=77&season=1&ep=4": 0,
		"t=tvsearch&imdbid=0000009": 1, "t=tvsearch&imdbid=tt0000009": 1, "t=tvsearch&tvmazeid=1009": 1, "t=tvsearch&tvdbid=78": 0,
		"t=tvsearch&tvdbid=78&q=freifunk": 1, // the ID leads nowhere, the name does
	} {
		if got := len(f.newznab(params + key).Items); got != want {
			t.Errorf("%s: %d results instead of %d", params, got, want)
		}
	}
	attributes := map[string]string{}
	for _, a := range f.newznab("t=tvsearch&tvdbid=77" + key).Items[0].Attributes {
		attributes[a.Name] = a.Value
	}
	for name, want := range map[string]string{"tvdbid": "77", "imdb": "0000009", "season": "1", "episode": "3", "tvtitle": "Freifunk Doku"} {
		if attributes[name] != want {
			t.Errorf("%s = %q", name, attributes[name])
		}
	}
}

// Programs that search by name use the title and year of their own database.
func TestNewznabFindsFilmsUnderOtherNames(t *testing.T) {
	f, key := startWithKey(t)
	films := fakes.NewFilmDatabase(
		fakes.Film{ID: 9, Name: "Die Insel der besonderen Kinder", Original: "Miss Peregrine's Home for Peculiar Children", Year: 2016, IMDb: "tt0000009"},
		fakes.Film{ID: 10, Name: "Kingsman: The Secret Service", Year: 2015, IMDb: "tt0000010"},
		fakes.Film{ID: 11, Series: true, Name: "Haus des Geldes", Original: "La casa de papel", Year: 2017, IMDb: "tt0000011", TVDB: 78},
		fakes.Film{ID: 12, Series: true, Name: "Die Reise", Original: "The Journey", Year: 2007, IMDb: "tt0000012", TVDB: 79},
		fakes.Film{ID: 13, Name: "Midnight Episode", Year: 1950, IMDb: "tt0000013"},
		fakes.Film{ID: 14, Name: "Eine starke Welt: Episode 0", Original: "Strong World: Episode 0", Year: 2010, IMDb: "tt0000014"})
	t.Cleanup(films.Close)
	f.titles.UseServers(films.URL+"/tmdb", films.URL+"/tvmaze")
	for _, name := range []string{"Die.Insel.der.besonderen.Kinder.2016.German.1080p.BluRay.x264-A", "Kingsman.The.Secret.Service.2014.German.1080p.BluRay.x264-B",
		"Haus.des.Geldes.S01E02.German.720p.WEB.x264-C", "Haus.des.Geldes.S01E03.German.720p.WEB.x264-C",
		"Die.Reise.E03.German.720p.WEB.x264-D", "Die.Reise.E446.German.720p.WEB.x264-D",
		"Midnight.Episode.1950.German.1080p.BluRay.x264-E", "Strong.World.Episode.0.German.2010.1080p.BluRay.x264-E"} {
		f.post(fakes.Upload(name, fakes.Volumes("file", 1), 200, 0))
	}
	f.check(f.store.SaveMetadata(store.Metadata{Enabled: true, TMDBKey: "key"}))
	f.check(f.titles.Update(t.Context(), func(_, _ int64) {}))
	if _, raw := f.browser().send("GET", "/api?t=caps", nil); !strings.Contains(string(raw), `supportedParams="q,imdbid,tmdbid"`) {
		t.Errorf("%s", raw)
	}
	for params, want := range map[string]int{
		"t=movie&q=Kingsman+The+Secret+Service+2015": 1, "t=search&q=Kingsman+The+Secret+Service+(2015)": 1, "t=movie&q=Kingsman+The+Secret+Service&year=2015": 1,
		"t=movie&q=Kingsman+The+Secret+Service+2014": 1, "t=movie&q=Kingsman+The+Secret+Service+2009": 0, "t=movie&imdbid=0000010": 1,
		"t=movie&q=Miss+Peregrines+Home+for+Peculiar+Children+2016": 1, "t=movie&q=Miss+Peregrines+Home+for+Peculiar+Children+2016&cat=5000": 0,
		"t=tvsearch&q=La+casa+de+papel": 2, "t=tvsearch&q=La+casa+de+papel&season=1&ep=3": 1, "t=search&q=La+casa+de+papel+S01E02": 1, "t=search&q=La+casa+de+papel+S02": 0,
		// "Episode" as part of the title of a film
		"t=movie&imdbid=0000013&cat=2000": 1, "t=movie&q=Midnight+Episode+1950&cat=2000": 1, "t=search&q=Midnight+Episode+1950": 1,
		"t=movie&imdbid=0000014&cat=2000": 1, "t=movie&q=Eine+starke+Welt+Episode+0+2010&cat=2000": 1,
		"t=search&q=Geldes": 2, "t=search&q=2015": 0,
		"t=search&q=Die+Reise+446": 1, "t=search&q=The+Journey+446": 1, "t=search&q=The+Journey+E446": 1, "t=search&q=The+Journey+447": 0,
		"t=tvsearch&tvdbid=79&season=1&ep=3": 1, "t=tvsearch&q=The+Journey&season=1&ep=3": 1, "t=tvsearch&tvdbid=79&season=2&ep=3": 0,
		// a bare number belongs to the series, it is never searched for on its own
		"t=tvsearch&tvdbid=79&q=446": 1, "t=tvsearch&tvdbid=79&q=03": 1, "t=tvsearch&tvdbid=79&q=447": 0, "t=tvsearch&tvdbid=78&q=446": 0, "t=tvsearch&tvdbid=99&q=446": 0,
	} {
		if got := len(f.newznab(params + key).Items); got != want {
			t.Errorf("%s: %d results instead of %d", params, got, want)
		}
	}
	for params, failed := range map[string]bool{"t=tvsearch&tvdbid=99&season=1&ep=3": false, "t=tvsearch&tvdbid=99&q=446": false, "t=tvsearch&rid=99&q=446": true} {
		if _, raw := f.browser().send("GET", "/api?"+params+key, nil); strings.Contains(string(raw), "<error") != failed {
			t.Errorf("%s: %s", params, raw) // Sonarr stops asking for a while after an error
		}
	}
	films.Requests()
	f.newznab("t=movie&q=Miss+Peregrines+Home+for+Peculiar+Children+2016" + key)
	if requests := films.Requests(); len(requests) != 0 {
		t.Errorf("asked again: %q", requests)
	}
}
