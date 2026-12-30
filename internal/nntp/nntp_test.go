package nntp_test

import (
	"context"
	"fmt"
	"net/textproto"
	"slices"
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
)

const group = "alt.binaries.test"

func start(t *testing.T) (*fakes.NewsServer, nntp.Config) {
	server, err := fakes.NewNewsServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server, nntp.Config{Host: "127.0.0.1", Port: server.Port(), Username: "user", Password: "secret", Connections: 3}
}

// ranges returns ranges of 10 articles each.
func ranges(last int64) func() (nntp.Range, bool) {
	next := int64(1)
	return func() (nntp.Range, bool) {
		r := nntp.Range{Low: next, High: min(next+9, last)}
		next += 10
		return r, r.Low <= last
	}
}

func fetchAll(t *testing.T, cfg nntp.Config, last int64) (numbers []int64) {
	pool := nntp.NewPool(cfg)
	defer pool.Close()
	for batch := range pool.Fetch(t.Context(), group, ranges(last)) {
		if batch.Err != nil {
			t.Fatal(batch.Err)
		}
		for _, a := range batch.Articles {
			numbers = append(numbers, a.Number)
		}
	}
	return numbers
}

func TestFetchKeepsOrderAndSurvivesDisconnects(t *testing.T) {
	server, cfg := start(t)
	server.Add(group, fakes.Upload("", fakes.Volumes("linux", 10), 10, 0)...)
	server.DropAfter = 4
	numbers := fetchAll(t, cfg, 100)
	if len(numbers) != 100 || !slices.IsSorted(numbers) {
		t.Errorf("%d articles, sorted: %v", len(numbers), slices.IsSorted(numbers))
	}
}

func TestServerWithoutXover(t *testing.T) {
	server, cfg := start(t)
	server.OnlyOver = true
	server.Add(group, fakes.Upload("", fakes.Volumes("linux", 2), 10, 0)...)
	if n := len(fetchAll(t, cfg, 40)); n != 20 { // 21–40 do not exist
		t.Errorf("%d articles", n)
	}
}

func TestHeadersAreRepaired(t *testing.T) {
	server, cfg := start(t)
	server.Add(group,
		fakes.Post{Subject: "K\xe4se"},                            // Windows-1252
		fakes.Post{Subject: "KÃ¤se Ã¼ber"},                        // encoded twice
		fakes.Post{Subject: "=?UTF-8?B?S8Okc2U=?="},               // RFC 2047
		fakes.Post{Subject: "K\x01ä\x0bse"},                       // forbidden in XML
		fakes.Post{Subject: "日本語 ok"},                             //
		fakes.Post{Subject: "x", MessageID: "bad id@example.org"}, // unusable
	)
	client, err := nntp.Dial(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	articles, err := client.Overview(group, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, a := range articles {
		subjects = append(subjects, a.Subject)
	}
	if want := []string{"Käse", "Käse über", "Käse", "Käse", "日本語 ok"}; !slices.Equal(subjects, want) {
		t.Errorf("%q", subjects)
	}
}

func TestWrongPassword(t *testing.T) {
	_, cfg := start(t)
	cfg.Password = "wrong"
	err := nntp.Check(context.Background(), cfg)
	if status, ok := err.(*textproto.Error); !ok || status.Code != 481 {
		t.Errorf("%v", err)
	}
}

func TestLineBreaksCannotInjectCommands(t *testing.T) {
	_, cfg := start(t)
	client, err := nntp.Dial(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, _, err := client.Group("a\r\nQUIT"); err == nil {
		t.Error("line break was let through")
	}
}

func TestShareLimitsConnections(t *testing.T) {
	server, cfg := start(t)
	server.Delay = 5 * time.Millisecond
	server.Add(group, fakes.Upload("", fakes.Volumes("linux", 10), 10, 0)...)
	cfg.Connections = 8
	pool := nntp.NewPool(cfg)
	defer pool.Close()
	for _, limit := range []int{2, 0} {
		for range pool.Share(limit).Fetch(t.Context(), group, ranges(100)) {
		}
		peak := server.Peak()
		if limit > 0 && peak > limit || limit == 0 && peak < 3 {
			t.Errorf("limit %d: %d connections", limit, peak)
		}
	}
}

func TestConnectionsAreGivenUpWhenTheServerRefusesMore(t *testing.T) {
	nntp.Backoff, nntp.Rest = time.Millisecond, time.Hour
	server, cfg := start(t)
	server.Delay, server.MaxConnections, cfg.Connections = time.Millisecond, 2, 6
	server.Add(group, fakes.Upload("", fakes.Volumes("linux", 10), 10, 0)...)
	pool := nntp.NewPool(cfg)
	seen := 0
	for batch := range pool.Fetch(t.Context(), group, ranges(100)) {
		if batch.Err != nil {
			t.Fatal(batch.Err)
		}
		seen += len(batch.Articles)
	}
	if seen != 100 || pool.Resting() == 0 {
		t.Errorf("%d articles, %d connections resting", seen, pool.Resting())
	}
	done := make(chan struct{})
	go func() { pool.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waits for resting connections")
	}
}

func TestGroupsAreFoundOnEveryServer(t *testing.T) {
	server, cfg := start(t)
	two := []fakes.Post{{Subject: "a"}, {Subject: "b"}}
	server.Add("alt.binaries.Linux.other", two...)
	server.Add("alt.binaries.linux", two...)
	server.Add(group, two...)
	server.Add("alt.binaries.freeware") // without posts
	find := func(text string) (names []string, listed bool) {
		client, err := nntp.Dial(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		groups, unlisted, err := client.FindGroups(text)
		if err != nil || groups == nil {
			t.Fatalf("%s: %#v, %v", text, groups, err)
		}
		for _, g := range groups {
			if names = append(names, g.Name); g.Articles != 2 && text != "freeware" {
				t.Errorf("%+v", g)
			}
		}
		slices.Sort(names)
		return names, unlisted == nil
	}
	all := []string{"alt.binaries.Linux.other", "alt.binaries.linux"}
	for list, want := range map[string][]string{
		"": {"alt.binaries.linux"}, "empty": all, "refused": all, "all": all, "active": all, "reader": all,
		"none": {"alt.binaries.linux"}, "off": {"alt.binaries.linux"}, // only what is well-known
	} {
		server.List = list
		if names, listed := find("linux"); !slices.Equal(names, want) || listed != (list != "none" && list != "off") {
			t.Errorf("%q: %q, %v", list, names, listed)
		}
		if names, _ := find("nothing.like.this"); names != nil {
			t.Errorf("%q: %q", list, names)
		}
		if names, listed := find("freeware"); !listed && names != nil {
			t.Errorf("%q: empty groups are no use: %q", list, names)
		}
		if names, _ := find("alt.binaries.Linux.other"); !slices.Contains(names, "alt.binaries.Linux.other") && list != "" {
			t.Errorf("%q: complete name is not found: %q", list, names)
		}
	}
}

func TestMissingAsksForManyAtOnce(t *testing.T) {
	server, cfg := start(t)
	var posts []fakes.Post
	var ids []string
	for i := range 70 {
		id := fmt.Sprintf("%d@example.org", i)
		posts, ids = append(posts, fakes.Post{Subject: "x", MessageID: id, Gone: i%10 == 3}), append(ids, id)
	}
	server.Add(group, posts...)
	pool := nntp.NewPool(cfg)
	defer pool.Close()
	ask := func() (missing []string) {
		t.Helper()
		if err := pool.Use(t.Context(), func(c *nntp.Client) (err error) {
			missing, err = c.Missing(ids)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return missing
	}
	want := []string{"3@example.org", "13@example.org", "23@example.org", "33@example.org", "43@example.org", "53@example.org", "63@example.org"}
	if got := ask(); !slices.Equal(got, want) {
		t.Errorf("%q are missing", got)
	}
	if server.Peak() != 1 {
		t.Error("needs more than one connection")
	}
}

func TestMissingOnServersThatForgetCommands(t *testing.T) {
	server, cfg := start(t)
	server.Forgetful = true
	server.Add(group, fakes.Post{Subject: "x", MessageID: "1@x"}, fakes.Post{Subject: "x", MessageID: "2@x", Gone: true}, fakes.Post{Subject: "x", MessageID: "3@x"})
	nntp.Patience = 50 * time.Millisecond
	defer func() { nntp.Patience = 20 * time.Second }()
	pool := nntp.NewPool(cfg)
	defer pool.Close()
	for range 2 {
		var missing []string
		if err := pool.Use(t.Context(), func(c *nntp.Client) (err error) {
			missing, err = c.Missing([]string{"1@x", "2@x", "3@x"})
			return err
		}); err != nil || !slices.Equal(missing, []string{"2@x"}) {
			t.Errorf("%q are missing, %v", missing, err)
		}
	}
}
