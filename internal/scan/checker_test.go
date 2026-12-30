package scan

import (
	"context"
	"errors"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

func elsewhere(t *testing.T) (*fakes.NewsServer, nntp.Config) {
	server, err := fakes.NewNewsServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server, nntp.Config{Host: "localhost", Port: server.Port(), Username: "user", Password: "secret", Connections: 2}
}

// The provider has the groups, but only the other server has the articles.
func TestContentsCanBeCheckedElsewhere(t *testing.T) {
	f := setup(t, 7)
	upload := func(name string) (posts, headers []fakes.Post) {
		posts = fakes.UploadData("", map[string][]byte{name + ".rar": fakes.RAR(false, name+".iso")}, []string{name + ".rar"}, 1000)
		for i := range posts {
			posts[i].MessageID, posts[i].Size = name+"@example.org", 3_000_000
		}
		headers = append(headers, posts...)
		for i := range headers {
			headers[i].Gone = true
		}
		return posts, headers
	}
	server, config := elsewhere(t)
	articles, headers := upload("debian-12")
	server.Add("nobody.reads.this", articles...)
	f.server.Add(group, headers...)

	f.cycle()
	if f.visible() != 0 {
		t.Fatal("the provider does not have the article")
	}
	f.check(f.store.SaveChecker(config))
	f.run(Check)
	_, found, err := f.store.Search(store.Query{Limit: 10})
	f.check(err)
	if len(found) != 1 || found[0].Checked == 0 || len(found[0].Contents) != 1 {
		t.Fatalf("what counted as missing was not checked again: %+v", found)
	}

	articles, headers = upload("fedora-40") // new posts still come from the provider
	server.Add("nobody.reads.this", articles...)
	f.server.Add(group, headers...)
	f.cycle()
	if f.visible() != 2 {
		t.Errorf("%d releases", f.visible())
	}

	f.check(f.store.RemoveChecker())
	_, headers = upload("ubuntu-24")
	f.server.Add(group, headers...)
	f.cycle()
	if f.visible() != 2 {
		t.Error("the other server is still in use")
	}
}

func TestServerMustTellWhatItHas(t *testing.T) {
	server, config := elsewhere(t)
	if err := nntp.CheckLookup(context.Background(), config); err != nil {
		t.Error(err)
	}
	server.Boastful = true
	if err := nntp.CheckLookup(context.Background(), config); !errors.Is(err, nntp.ErrNoLookup) || Explain(err).Key != "problem.no_lookup" {
		t.Error(err)
	}
	config.Password = "wrong"
	if err := nntp.CheckLookup(context.Background(), config); err == nil || Explain(err).Key != "problem.credentials" {
		t.Error(err)
	}
}
