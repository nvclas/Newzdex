package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/metadata"
	"newzdex/internal/nntp"
	"newzdex/internal/scan"
	"newzdex/internal/store"
	"newzdex/internal/testdb"
)

const password = "long password"

type fixture struct {
	*testing.T
	store   *store.Store
	scanner *scan.Scanner
	titles  *metadata.Resolver
	server  *Server
	url     string
}

func start(t *testing.T) *fixture {
	db, err := store.Open(testdb.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	titles := metadata.New(db)
	scanner := scan.New(db, titles)
	server := New(db, scanner, titles)
	site := httptest.NewServer(server.Handler())
	t.Cleanup(func() { site.Close(); db.Close() })
	return &fixture{t, db, scanner, titles, server, site.URL}
}

// fill creates two releases.
func (f *fixture) fill() {
	f.check(f.store.AddGroup(store.GroupChoice{Name: "alt.binaries.test", BackfillDays: 7}))
	f.post(append(fakes.Upload("", []string{"debian-12-amd64.iso.001", "debian-12-amd64.iso.002"}, 3, time.Hour),
		fakes.Upload("Freifunk Doku S01E03", fakes.Volumes("doku", 1), 2, 5*24*time.Hour)...))
}

func (f *fixture) post(posts []fakes.Post) { f.postAs("Anna & Bert <a@example.org>", posts) }

func (f *fixture) postAs(poster string, posts []fakes.Post) {
	var articles []nntp.Article
	for i, p := range posts {
		articles = append(articles, nntp.Article{Number: int64(i + 1), Subject: p.Subject, Poster: poster,
			Date: time.Now().Add(-p.Age).Unix(), MessageID: p.Subject + poster, Size: 750_000})
	}
	_, err := f.store.Ingest("alt.binaries.test", store.Mark{}, articles)
	f.check(err)
}

func (f *fixture) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

// browser is a client with its own cookies.
type browser struct {
	*fixture
	client *http.Client
	header http.Header
}

func (f *fixture) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{f, &http.Client{Jar: jar}, http.Header{}}
}

func (f *fixture) withKey(user int64, manage bool) *browser {
	key, err := f.store.CreateAPIKey(user, "Test", manage)
	f.check(err)
	b := f.browser()
	b.header.Set("Authorization", "Bearer "+key)
	return b
}

func (b *browser) send(method, path string, body any) (*http.Response, []byte) {
	b.Helper()
	var content io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		content = bytes.NewReader(raw)
	}
	r, err := http.NewRequest(method, b.url+path, content)
	b.check(err)
	r.Header = b.header.Clone()
	response, err := b.client.Do(r)
	b.check(err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	b.check(err)
	return response, raw
}

// api calls the JSON API and checks the status.
func (b *browser) api(method, path string, body any, status int) (result map[string]any) {
	b.Helper()
	response, raw := b.send(method, "/api/v1"+path, body)
	if response.StatusCode != status {
		b.Fatalf("%s %s: status %d instead of %d: %s", method, path, response.StatusCode, status, raw)
	}
	json.Unmarshal(raw, &result)
	return result
}

// admin sets up the first account and is signed in afterwards.
func (f *fixture) admin() *browser {
	b := f.browser()
	b.api("POST", "/setup", credentials{"anna", password}, 200)
	return b
}

// user creates another account and signs it in.
func (f *fixture) user(name string) (*browser, store.User) {
	u, err := f.store.CreateUser(store.NewUser{Name: name, Password: password}, false)
	f.check(err)
	b := f.browser()
	b.api("POST", "/login", credentials{name, password}, 200)
	return b, u
}
