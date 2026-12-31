package store

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"newzdex/internal/fakes"
)

const slogan = ">>>Somebody for Usenet-Example.info and Powered by Example.com<<<"

var advertised = []string{"Der.lange.Weg.2010.German.720p.BluRay.x264-DEMO", "Tiere.der.Nacht.S01E03.German.DOKU.720p.HDTV.x264-DEMO"}

func sloganPosts(name string) (posts []fakes.Post) {
	for i, end := range []string{"par2", "nfo", "part01.rar", "part02.rar"} {
		posts = append(posts, fakes.Post{Subject: fmt.Sprintf(`[%02d/04] - "%s.%s" - 1,47 GB %s yEnc (1/1)`, i+1, name, end, slogan)})
	}
	return posts
}

func TestSameAdvertIsNotTheSameUpload(t *testing.T) {
	s := open(t)
	one, two := sloganPosts(advertised[0]), sloganPosts(advertised[1])
	s.add(t, one[0], two[1], one[2], two[3]) // both leave gaps that the other one would fit into
	s.forgetFiles()
	s.add(t, two[0], one[1], two[2], one[3])
	apart(t, s)
}

func apart(t *testing.T, s *Store) {
	t.Helper()
	list := s.find(t, Query{Junk: true}) // too small for films
	got := names(list)
	slices.Sort(got)
	if !slices.Equal(got, advertised) {
		t.Fatalf("%q", got)
	}
	for _, r := range list {
		if r.Files != 4 || r.Completion != 100 {
			t.Errorf("%s: %d files, %v %%", r.Name, r.Files, r.Completion)
		}
	}
}

// Earlier versions made one release of both.
func TestMixedReleasesAreTakenApart(t *testing.T) {
	s := open(t)
	s.add(t, slices.Concat(sloganPosts(advertised[0]), sloganPosts(advertised[1]))...)
	for _, statement := range []string{
		"UPDATE files SET release_id = (SELECT min(id) FROM releases)",
		"DELETE FROM releases WHERE id > (SELECT min(id) FROM releases)",
		"UPDATE releases SET prefix = '" + slogan + "'",
		"UPDATE settings SET value = '11' WHERE name = 'rules'",
	} {
		_, err := s.db.exec(statement)
		check(t, err)
	}
	s.forgetFiles()
	check(t, s.Recalculate(context.Background(), func(int64, int64) {}))
	apart(t, s)
}
