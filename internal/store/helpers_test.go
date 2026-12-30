package store

import (
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/testdb"
)

const testGroup = "alt.binaries.test"

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(testdb.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	check(t, s.AddGroup(GroupChoice{Name: testGroup, BackfillDays: 7}))
	return s
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func articles(posts []fakes.Post) (list []nntp.Article) {
	for i, p := range posts {
		if p.MessageID == "" {
			p.MessageID = p.Subject // unique enough
		}
		if p.Poster == "" {
			p.Poster = "a@example.org"
		}
		list = append(list, nntp.Article{Number: int64(i + 1), Subject: p.Subject, Poster: p.Poster,
			Date: time.Now().Add(-p.Age).Unix(), MessageID: p.MessageID, Size: 750_000})
	}
	return list
}

func (s *Store) add(t *testing.T, posts ...fakes.Post) (dropped int) {
	t.Helper()
	return s.addTo(t, testGroup, posts...)
}

func (s *Store) addTo(t *testing.T, group string, posts ...fakes.Post) int {
	t.Helper()
	dropped, err := s.Ingest(group, Mark{}, articles(posts))
	check(t, err)
	return dropped
}

func (s *Store) find(t *testing.T, q Query) []Release {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 100
	}
	total, list, err := s.Search(q)
	check(t, err)
	if total != len(list) && q.Offset == 0 && len(list) < q.Limit {
		t.Fatalf("total %d, but %d results", total, len(list))
	}
	return list
}

// forgetFiles empties the cache, as after a restart.
func (s *Store) forgetFiles() {
	s.mu.Lock()
	s.files.clear()
	s.mu.Unlock()
}

func reasonNames(r Release) (list []string) {
	for _, reason := range r.Junk {
		list = append(list, reason.Name)
	}
	return list
}

func names(list []Release) (result []string) {
	for _, r := range list {
		result = append(result, r.Name)
	}
	return result
}
