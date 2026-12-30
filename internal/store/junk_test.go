package store

import (
	"slices"
	"testing"
	"time"

	"newzdex/internal/archive"
	"newzdex/internal/fakes"
	"newzdex/internal/parse"
)

func (s *Store) change(t *testing.T, edit func(*Filter)) {
	t.Helper()
	filter := s.Settings().Filter
	edit(&filter)
	check(t, s.SaveFilter(filter))
}

func TestBlockedPosters(t *testing.T) {
	s := open(t)
	spam := fakes.Upload("", debian, 1, 0)
	for i := range spam {
		spam[i].Poster = "Spammer <spam@example.org>"
	}
	s.add(t, spam...)
	s.change(t, func(f *Filter) { f.BlockedPosters = []string{"SPAM@"} })
	if r := one(t, s.find(t, Query{Junk: true})); !slices.Equal(reasonNames(r), []string{"blocked"}) {
		t.Errorf("index: %q", r.Junk)
	}
	s.forgetFiles()
	if dropped := s.add(t, fakes.Post{Subject: `"neu.rar" yEnc (1/1)`, Poster: "Spammer <spam@example.org>"}); dropped != 1 {
		t.Error("new post was accepted")
	}
	s.change(t, func(f *Filter) { f.BlockedPosters = nil })
	one(t, s.find(t, Query{}))
}

func TestImplausibleSize(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("Doku 1080p", fakes.Volumes("doku", 1), 3, 0)...)
	if r := one(t, s.find(t, Query{Junk: true})); !slices.Equal(reasonNames(r), []string{"implausible"}) {
		t.Errorf("%q", r.Junk)
	}
}

func TestDuplicatesKeepTheOldestComplete(t *testing.T) {
	s := open(t)
	for i, age := range []time.Duration{72 * time.Hour, 36 * time.Hour, 0} { // distance greater than the time window
		posts := fakes.Upload("", debian, 3, age)
		for j := range posts {
			posts[j].MessageID = posts[j].Subject + age.String()
		}
		if i == 0 {
			posts = posts[1:] // the oldest one is incomplete
		}
		s.add(t, posts...)
	}
	s.change(t, func(f *Filter) { f.MinCompletion = 80 })
	check(t, s.MarkDuplicates())
	visible := one(t, s.find(t, Query{}))
	if age := time.Now().Unix() - visible.Posted; age < 35*3600 || age > 37*3600 {
		t.Errorf("the visible upload is %d hours old", age/3600)
	}
	others, err := s.Alternatives(visible)
	check(t, err)
	if len(others) != 2 {
		t.Errorf("%d other uploads", len(others))
	}
	check(t, s.DeleteRelease(visible.GUID)) // then the next one takes its place
	check(t, s.MarkDuplicates())
	one(t, s.find(t, Query{}))
}

func TestApprovalOverridesFiltersAndPurge(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 0)[:4]...)
	r := one(t, s.find(t, Query{Junk: true}))
	check(t, s.Approve(r.GUID, true))
	if r := one(t, s.find(t, Query{})); !r.Approved || r.Junk != nil {
		t.Errorf("%+v", r)
	}
	_, err := s.db.exec("UPDATE releases SET updated = 0")
	check(t, err)
	if removed, err := s.Purge(); err != nil || removed != 0 {
		t.Errorf("%d deleted, %v", removed, err)
	}
	check(t, s.Approve(r.GUID, false))
	if removed, err := s.Purge(); err != nil || removed != 1 {
		t.Errorf("%d deleted, %v", removed, err)
	}
	total, log, err := s.Rejects("incomplete", 10, 0)
	check(t, err)
	if total != 1 || log[0].Name != "debian-12" {
		t.Errorf("log: %+v", log)
	}
}

// What is hopeless goes at once, everything that can still change waits for its time.
func TestHopelessGoesAtOnce(t *testing.T) {
	const old = 72 * time.Hour
	random, extra := hiddenNames[0], fakes.Upload("", debian, 3, old)
	incomplete := func(age time.Duration) []fakes.Post { return fakes.Upload("", debian, 3, age)[:4] }
	hidden := func(files int) []fakes.Post { return fakes.Upload("", fakes.Volumes(random, files), 400, old) }
	group := func(set string) func(*testing.T, *Store, Release) {
		return func(t *testing.T, s *Store, _ Release) {
			_, err := s.db.exec("UPDATE groups SET " + set)
			check(t, err)
		}
	}
	checked := func(result CheckResult) func(*testing.T, *Store, Release) {
		return func(t *testing.T, s *Store, r Release) { check(t, s.SaveCheck(r.ID, result, parse.Password)) }
	}
	cases := []struct {
		name   string
		posts  []fakes.Post
		change func(*testing.T, *Store, Release)
		gone   bool
	}{
		{"incomplete", incomplete(old), nil, true},
		{"incomplete, upload may still be running", incomplete(time.Hour), nil, false},
		{"incomplete, backfill is there right now", incomplete(old), group("exhausted = FALSE, low_date = extract(epoch FROM now())::bigint - 72 * 3600"), false},
		{"incomplete, backfill has not reached it", incomplete(old), group("exhausted = FALSE, low_date = extract(epoch FROM now())::bigint - 3600"), false},
		{"incomplete, backfill starts later", incomplete(old), group("exhausted = FALSE, low_date = 0"), false},
		{"incomplete, backfill is past it", incomplete(old), group("exhausted = FALSE, low_date = extract(epoch FROM now())::bigint - 200 * 3600"), true},
		{"incomplete, without backfill", incomplete(old), group("exhausted = FALSE, low_date = 0, backfill_days = 0"), true},
		{"incomplete, group removed", incomplete(old), func(t *testing.T, s *Store, _ Release) { check(t, s.DeleteGroup(testGroup)) }, true},
		{"incomplete, a gap is to be read again", incomplete(old), func(t *testing.T, s *Store, _ Release) { check(t, s.AddRetry(testGroup, 1, 9, true)) }, false},
		{"incomplete, but approved", incomplete(old), func(t *testing.T, s *Store, r Release) { check(t, s.Approve(r.GUID, true)) }, false},
		{"incomplete, but films may come back bit by bit", fakes.Upload("Sintel 2010 1080p", []string{"sintel.rar"}, 100, old)[:60], nil, false},
		{"incomplete and unwanted", fakes.Upload("Sintel 2010 1080p", []string{"sintel.rar"}, 100, old)[:60], func(t *testing.T, s *Store, _ Release) { s.include(t, "german") }, true},
		{"complete", extra, nil, false},
		{"password", extra, checked(CheckResult{Findings: parse.Password}), true},
		{"duplicate", extra, func(t *testing.T, s *Store, _ Release) {
			_, err := s.db.exec("UPDATE releases SET findings = ?", parse.Duplicate)
			check(t, err)
		}, false},
		{"blocked", extra, func(t *testing.T, s *Store, _ Release) {
			s.change(t, func(f *Filter) { f.BlockedPosters = []string{"a@example"} })
		}, true},
		{"unwanted", extra, func(t *testing.T, s *Store, _ Release) { s.include(t, "german") }, true},
		{"wanted", extra, func(t *testing.T, s *Store, _ Release) { s.include(t, "debian") }, false},
		{"not checked yet", extra, func(t *testing.T, s *Store, _ Release) { s.change(t, func(f *Filter) { f.HideUnchecked = true }) }, false},
		{"random name", hidden(2), nil, false},
		{"random name with terms", hidden(2), func(t *testing.T, s *Store, _ Release) { s.include(t, "german") }, false},
		{"random name, incomplete", hidden(2)[:300], nil, true},
		{"random name, nothing found", hidden(2), checked(CheckResult{Fingerprint: "x"}), true},
		{"random name, not looked for", hidden(2), func(t *testing.T, s *Store, _ Release) { s.change(t, func(f *Filter) { f.Resolve = false }) }, true},
		{"random name found, unwanted", hidden(2), func(t *testing.T, s *Store, r Release) {
			s.include(t, "german")
			checked(CheckResult{Resolved: parse.Candidate{Name: "Sintel.2010.1080p.WEB-DL.H.264-DEMO", Source: "nfo"}})(t, s, r)
		}, true},
		{"single file of a scattered upload", hidden(1), checked(CheckResult{Fingerprint: "x"}), false},
		{"PAR2 set looking for its files", hidden(1), checked(CheckResult{Suffix: ".par2", Resolved: parse.Candidate{Name: realName, Source: "par2"},
			Protected: []archive.Protected{{Name: realName + ".part1.rar", Fingerprint: "x"}, {Name: realName + ".part2.rar", Fingerprint: "y"}}}), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := open(t)
			group("exhausted = TRUE")(t, s, Release{})
			s.add(t, c.posts...)
			list := append(s.find(t, Query{}), s.find(t, Query{Junk: true})...)
			r := one(t, list)
			if c.change != nil {
				c.change(t, s, r)
			}
			if removed, err := s.Purge(); err != nil || removed != 0 {
				t.Fatalf("switched off: %d deleted, %v", removed, err)
			}
			s.change(t, func(f *Filter) { f.PurgeAtOnce = true })
			if removed, err := s.Purge(); err != nil || (removed == 1) != c.gone {
				t.Errorf("%d deleted, %v", removed, err)
			}
		})
	}
}

func TestUncheckedReleasesCanWait(t *testing.T) {
	s := open(t)
	s.add(t, fakes.Upload("", debian, 3, 0)...)
	s.change(t, func(f *Filter) { f.HideUnchecked = true })
	r := one(t, s.find(t, Query{Junk: true}))
	if !slices.Equal(reasonNames(r), []string{"unchecked"}) {
		t.Errorf("%q", r.Junk)
	}
	waiting, err := s.Unchecked(10)
	check(t, err)
	if len(waiting) != 1 {
		t.Fatalf("%d waiting", len(waiting))
	}
	check(t, s.SaveCheck(r.ID, CheckResult{Findings: parse.Password, Contents: []string{"a", "b"}, NFO: "Hello"}, parse.Password))
	if r := one(t, s.find(t, Query{Junk: true})); !slices.Equal(reasonNames(r), []string{"password"}) || !r.Password || len(r.Contents) != 2 {
		t.Errorf("%+v", r)
	}
	check(t, s.RequestCheck(r.GUID))
	check(t, s.PostponeCheck(r.ID))
	if waiting, _ := s.Unchecked(10); len(waiting) != 0 {
		t.Error("postponed check is due again at once")
	}
}

func TestRelevancePutsNameMatchesFirst(t *testing.T) {
	s := open(t)
	for _, name := range []string{"ubuntu-24", "fedora-41", "alpine-3", "gentoo-23"} {
		s.add(t, fakes.Upload("", []string{name + ".rar"}, 2, 0)...)
	}
	s.add(t, fakes.Upload("Fedora 40 Sammlung mit allerlei Zubehör", []string{"debian.rar"}, 2, 0)...) // matches only in the file name
	s.add(t, fakes.Upload("", []string{"debian-live-12.rar"}, 2, 300*24*time.Hour)...)
	got := names(s.find(t, Query{Text: "debian", Sort: "relevance"}))
	if len(got) != 2 || got[0] != "debian-live-12" {
		t.Errorf("%q", got)
	}
}
