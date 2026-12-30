package server

import (
	"encoding/json"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

func TestReleaseDetailsAndApproval(t *testing.T) {
	f := start(t)
	admin := f.admin()
	f.fill()
	list := func(query string) []any {
		t.Helper()
		return admin.api("GET", "/releases"+query, nil, 200)["releases"].([]any)
	}
	guid := list("?q=debian&sort=relevance")[0].(map[string]any)["guid"].(string)
	details := admin.api("GET", "/releases/"+guid, nil, 200)
	if len(details["file_list"].([]any)) != 2 || details["alternatives"] == nil {
		t.Errorf("%v", details)
	}
	filter := f.store.Settings().Filter
	filter.MinSizeMB = 1000
	admin.api("PUT", "/settings/filter", filter, 204)
	if len(list("")) != 0 || len(list("?junk=true")) != 2 {
		t.Fatal("filter does not work at once")
	}
	admin.api("PUT", "/releases/"+guid+"/approval", approval{true}, 204)
	if len(list("")) != 1 || len(list("?junk=true")) != 1 {
		t.Error("approval does not work")
	}
	admin.api("PUT", "/releases/does-not-exist/approval", approval{true}, 404)
	admin.api("POST", "/releases/"+guid+"/check", nil, 204)
	admin.api("DELETE", "/releases/"+guid, nil, 204)
	admin.api("GET", "/releases/"+guid, nil, 404)
}

func TestOnlyAdminsSeeJunk(t *testing.T) {
	f := start(t)
	f.admin()
	user, _ := f.user("bert")
	user.api("GET", "/releases?junk=true", nil, 403)
	user.api("GET", "/releases", nil, 200)
}

func TestOpenAPIListsEveryRoute(t *testing.T) {
	f := start(t)
	document := f.browser().api("GET", "/openapi.json", nil, 200)
	paths := document["paths"].(map[string]any)
	for _, r := range (&Server{}).routes() {
		methods, _ := paths[r.path].(map[string]any)
		if methods[strings.ToLower(r.method)] == nil {
			t.Errorf("%s %s is missing", r.method, r.path)
		}
	}
}

func TestSearchFilters(t *testing.T) {
	f := start(t)
	admin := f.admin()
	f.fill()
	for _, name := range []string{"Freie.Doku.2023.German.2160p.BluRay.x265-XYZ", "Freie.Doku.2022.English.1080p.WEB-DL.H264-ABC"} {
		f.post(fakes.Upload("", []string{name + ".rar"}, 400, 0))
	}
	for query, want := range map[string]float64{
		"": 4, "language=german&resolution=4k&source=blu-ray&release_group=xyz": 1, "language=de,en": 2, "language=en&resolution=2160p": 0,
		"codec=h265,h264&q=2022": 1, "group=alt.binaries.test&resolution=1080p": 1, "language=": 4,
	} {
		if got := admin.api("GET", "/releases?"+query, nil, 200)["total"]; got != want {
			t.Errorf("%s: %v results instead of %v", query, got, want)
		}
	}
	admin.api("GET", "/releases?resolution=riesig", nil, 400)

	user, _ := f.user("bert")
	choices := user.api("GET", "/filters", nil, 200)
	if len(choices["facets"].([]any)) != 6 || len(choices["newsgroups"].([]any)) != 1 {
		t.Errorf("%v", choices)
	}

	german := includeInput{[]string{"german"}}
	if p := admin.api("POST", "/settings/filter/preview", german, 200); p["matching"] != 1.0 || p["total"] != 4.0 {
		t.Errorf("%v", p)
	}
	user.api("POST", "/settings/filter/preview", german, 403)
	filter := f.store.Settings().Filter
	filter.Include = german.Include
	admin.api("PUT", "/settings/filter", filter, 204)
	if got := admin.api("GET", "/releases", nil, 200)["total"]; got != 1.0 {
		t.Errorf("%v visible", got)
	}
	if status := admin.api("GET", "/status", nil, 200); len(status["include"].([]any)) != 1 {
		t.Errorf("%v", status["include"])
	}
}

// The interface counts and walks through lists, so an empty one must not become null.
func TestListsAreNeverNull(t *testing.T) {
	news, err := fakes.NewNewsServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(news.Close)
	f := start(t)
	admin := f.admin()
	f.check(f.store.SaveProvider(nntp.Config{Host: "127.0.0.1", Port: news.Port(), Username: "user", Password: "secret", Connections: 2}))
	allowed := map[string]bool{"user": true, "media": true, "title": true} // a single thing that may be missing
	var walk func(path, name string, value any)
	walk = func(path, name string, value any) {
		switch value := value.(type) {
		case nil:
			if !allowed[name] {
				t.Errorf("%s: %q is null", path, name)
			}
		case map[string]any:
			for name, item := range value {
				walk(path, name, item)
			}
		case []any:
			for _, item := range value {
				walk(path, name, item)
			}
		}
	}
	look := func() {
		var paths []string
		for _, r := range f.server.routes() {
			if r.method == "GET" && !strings.Contains(r.path, "{") {
				paths = append(paths, r.path+"?q=nothing", r.path+"?q=")
			}
		}
		for _, path := range paths {
			response, raw := admin.send("GET", "/api/v1"+path, nil)
			var value any
			if json.Unmarshal(raw, &value) != nil {
				t.Errorf("%s: %s", path, raw)
			}
			if response.StatusCode == 200 {
				walk(path, "answer", value)
			}
		}
	}
	look()
	f.fill()
	_, releases, err := f.store.Search(store.Query{Limit: 10})
	f.check(err)
	for _, r := range releases {
		var value any
		_, raw := admin.send("GET", "/api/v1/releases/"+r.GUID, nil)
		json.Unmarshal(raw, &value)
		walk("release", "answer", value)
	}
	look()
}
