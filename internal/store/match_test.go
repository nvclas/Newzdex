package store

import (
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/testdb"
)

// The files of an upload find each other even if it takes a week, read backwards.
func TestUploadOverSeveralDays(t *testing.T) {
	s := open(t)
	names := fakes.Volumes("a8f3c0d19e77b2aa4410", 8)
	posts := fakes.Upload("", names, 400, 0)
	for i := range posts {
		posts[i].Age = time.Duration(7-i/400) * 20 * time.Hour
	}
	for i := len(posts); i > 0; i -= 400 {
		s.add(t, posts[i-400:i]...)
	}
	if r := one(t, s.find(t, Query{Junk: true})); r.Files != 8 || r.Completion != 100 {
		t.Errorf("%d files, %v %%", r.Files, r.Completion)
	}
}

// The version before knew the keys of a release, but not its days.
func TestKeysWithoutDaysAreConverted(t *testing.T) {
	address := testdb.Address(t)
	s, err := Open(address)
	check(t, err)
	check(t, s.AddGroup(GroupChoice{Name: testGroup, BackfillDays: 7}))
	posts := fakes.Upload("", fakes.Volumes("a8f3c0d19e77b2aa4410", 4), 400, 50*time.Hour)
	s.add(t, posts[800:]...)
	for _, query := range []string{
		"CREATE TABLE release_keys (key BYTEA NOT NULL, release_id BIGINT NOT NULL REFERENCES releases ON DELETE CASCADE, PRIMARY KEY (key, release_id))",
		"INSERT INTO release_keys SELECT DISTINCT key, release_id FROM release_days",
		"DROP TABLE release_days",
	} {
		_, err := s.db.exec(query)
		check(t, err)
	}
	s.Close()
	for range 2 { // the second time there is nothing left to do
		s, err = Open(address)
		check(t, err)
		defer s.Close()
	}
	s.add(t, posts[:800]...)
	if r := one(t, append(s.find(t, Query{}), s.find(t, Query{Junk: true})...)); r.Files != 4 || r.Completion != 100 {
		t.Errorf("%d files, %v %%", r.Files, r.Completion)
	}
}
