package scan

import (
	"context"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
	"newzdex/internal/testdb"
)

const group = "alt.binaries.test"

func init() { nntp.Backoff, watchEvery = time.Millisecond, 20*time.Millisecond }

type fixture struct {
	*testing.T
	server  *fakes.NewsServer
	store   *store.Store
	scanner *Scanner
}

func setup(t *testing.T, backfillDays int) *fixture {
	server, err := fakes.NewNewsServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	db, err := store.Open(testdb.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	f := &fixture{t, server, db, New(db, noTitles{})}
	f.connect("secret")
	f.check(db.AddGroup(store.GroupChoice{Name: group, BackfillDays: backfillDays}))
	f.jobs(func(j *store.Jobs) { j.MaxLoad = 0 }) // the machine may be busy during tests
	return f
}

type noTitles struct{}

func (noTitles) Update(context.Context, func(done, total int64)) error { return nil }

func (f *fixture) jobs(change func(*store.Jobs)) {
	f.Helper()
	jobs := f.store.Settings().Jobs
	change(&jobs)
	f.check(f.store.SaveJobs(jobs))
}

func (f *fixture) connect(password string) {
	provider := f.store.Settings().Provider
	provider.Host, provider.Port, provider.TLS = "127.0.0.1", f.server.Port(), false
	provider.Username, provider.Password = "user", password
	f.check(f.store.SaveProvider(provider))
}

func (f *fixture) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

// run does one run, provided the job is allowed to run right now.
func (f *fixture) run(name string) Status {
	f.Helper()
	j, err := f.scanner.job(name)
	f.check(err)
	allowed, held, _ := f.scanner.allowance(j)
	if held != "" {
		return Status{Held: held}
	}
	f.scanner.once(context.Background(), j, allowed)
	return j.snapshot()
}

// cycle does one run of every job, one after the other.
func (f *fixture) cycle() Status {
	f.Helper()
	status := f.run(Live)
	f.run(Backfill)
	f.run(Check)
	return status
}

func (f *fixture) group(name string) store.Group {
	groups, err := f.store.Groups()
	f.check(err)
	for _, g := range groups {
		if g.Name == name {
			return g
		}
	}
	f.Fatalf("%s is missing", name)
	return store.Group{}
}

func (f *fixture) visible() int {
	total, _, err := f.store.Search(store.Query{Limit: 1})
	f.check(err)
	return total
}

func TestReadsOldAndNewWithoutRepeating(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 48*time.Hour)...)
	if status := f.cycle(); !status.Error.Empty() || status.Running {
		t.Fatalf("%+v", status)
	}
	if n := f.visible(); n != 1 {
		t.Fatalf("%d releases after the first run", n)
	}
	f.server.Fetched()
	f.server.Add(group, fakes.Upload("", fakes.Volumes("ubuntu-24", 2), 10, 0)...)
	f.cycle()
	if fetched := strings.Join(f.server.Fetched(), " "); fetched != "41-60" {
		t.Errorf("requested: %s", fetched)
	}
	if n := f.visible(); n != 2 {
		t.Errorf("%d releases after the second run", n)
	}
	f.cycle()
	if fetched := f.server.Fetched(); len(fetched) != 0 {
		t.Errorf("requested without new posts: %v", fetched)
	}
}

func TestBackfillStopsAtTheChosenAge(t *testing.T) {
	f := setup(t, 30)
	for i, age := range []time.Duration{90, 60, 10, 1} { // one batch each
		f.server.Add(group, fakes.Post{Number: int64(i*batchSize + 1), Subject: "x", Age: age * 24 * time.Hour},
			fakes.Post{Number: int64((i + 1) * batchSize), Subject: "x", Age: age * 24 * time.Hour})
	}
	f.cycle()
	g := f.group(group)
	if g.Low != batchSize+1 || g.High != 4*batchSize || g.Exhausted {
		t.Errorf("%+v", g)
	}
	f.check(f.store.UpdateGroup(store.GroupChoice{Name: group, Enabled: true, BackfillDays: 365})) // further back was requested
	f.cycle()
	if g := f.group(group); g.Low != 1 || !g.Exhausted {
		t.Errorf("%+v", g)
	}
}

func TestZeroDaysReadsOnlyNewPosts(t *testing.T) {
	f := setup(t, 0)
	f.server.Add(group, fakes.Upload("", []string{"alt-1.rar"}, 5, 0)...)
	f.cycle()
	f.server.Add(group, fakes.Upload("", []string{"neu-1.rar"}, 5, 0)...)
	f.cycle()
	if fetched := strings.Join(f.server.Fetched(), " "); fetched != "6-10" {
		t.Errorf("requested: %s", fetched)
	}
}

func TestServerRenumbered(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 0)...)
	f.cycle()
	f.server.Clear(group)
	f.server.Add(group, fakes.Upload("", []string{"fedora-40.rar"}, 5, 0)...)
	f.cycle() // recognizes the new numbering
	if n := f.visible(); n != 2 {
		t.Errorf("%d releases", n)
	}
}

// If someone withdraws the latest post, the highest number drops (RFC 3977,
// 6.1.1.2). That is not a new numbering.
func TestWithdrawnPostsDoNotRestartTheBackfill(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 48*time.Hour)...)
	f.cycle()
	f.server.Fetched()
	f.server.Remove(group, 39, 40)
	f.cycle()
	if g := f.group(group); g.High != 40 || g.Low != 1 || !g.Exhausted {
		t.Errorf("%+v", g)
	}
	if fetched := strings.Join(f.server.Fetched(), " "); fetched != "1-38" { // only the check, no new backfill
		t.Errorf("requested: %s", fetched)
	}
	posts := fakes.Upload("", fakes.Volumes("ubuntu-24", 2), 10, 0)
	posts[0].Number = 41 // the server does not assign the old numbers again
	f.server.Add(group, posts...)
	f.cycle()
	if g := f.group(group); g.High != 60 || f.visible() != 2 {
		t.Errorf("%+v, %d releases", g, f.visible())
	}
}

func TestOneBadGroupDoesNotStopTheOthers(t *testing.T) {
	f := setup(t, 7)
	f.check(f.store.AddGroup(store.GroupChoice{Name: "alt.aaa.does.not.exist", BackfillDays: 7}))
	f.server.Add(group, fakes.Upload("", []string{"debian-12.rar"}, 5, 0)...)
	if status := f.cycle(); !status.Error.Empty() {
		t.Error(status.Error)
	}
	if n := f.visible(); n != 1 {
		t.Errorf("%d releases", n)
	}
	if g := f.group("alt.aaa.does.not.exist"); !strings.Contains(g.Error.String(), "does not exist on the news server") {
		t.Errorf("%q", g.Error)
	}
}

// Large providers count far beyond four billion, and some leave gaps between numbers.
func TestHugeAndSparseNumbers(t *testing.T) {
	f := setup(t, 7)
	posts := fakes.Upload("", fakes.Volumes("debian-12", 3), 40, 24*time.Hour)
	for i := range posts {
		posts[i].Number = 150_053_500_000 + int64(i)*997
	}
	f.server.Add(group, posts...)
	f.cycle()
	f.cycle()
	if g := f.group(group); g.High != posts[len(posts)-1].Number || !g.Exhausted && g.Low > posts[0].Number {
		t.Errorf("%+v", g)
	}
	if _, found, err := f.store.Search(store.Query{Limit: 5}); err != nil || len(found) != 1 || found[0].Completion != 100 {
		t.Errorf("%+v, %v", found, err)
	}
}

func TestTooManyConnectionsAreNotAWrongPassword(t *testing.T) {
	for message, want := range map[string]string{
		"too many connections for your user": "problem.no_connection", "Invalid username or password": "problem.credentials",
	} {
		if got := Explain(&textproto.Error{Code: 482, Msg: message}); got.Key != want {
			t.Errorf("%s: %s", message, got.In("en"))
		}
	}
}

func TestWrongPasswordIsExplained(t *testing.T) {
	f := setup(t, 7)
	f.connect("not-the-one")
	if status := f.cycle(); !strings.Contains(status.Error.String(), "user name or password") || strings.Contains(status.Error.String(), "not-the-one") {
		t.Errorf("%q", status.Error)
	}
}

func TestContentsAreCheckedAndFakesDisappear(t *testing.T) {
	f := setup(t, 7)
	good := map[string][]byte{"debian-12.rar": fakes.RAR(false, "debian-12.iso"), "debian-12.nfo": []byte("Hello")}
	posts := fakes.UploadData("", good, []string{"debian-12.rar", "debian-12.nfo"}, 1000)
	posts[0].Size = 3_000_000
	f.server.Add(group, posts...)
	f.server.Add(group, fakes.UploadData("", map[string][]byte{"fedora-40.rar": fakes.RAR(true, "x")}, []string{"fedora-40.rar"}, 1000)...)
	gone := fakes.UploadData("", map[string][]byte{"ubuntu-24.rar": fakes.RAR(false, "x")}, []string{"ubuntu-24.rar"}, 10)
	for i := range gone {
		gone[i].Gone = i%2 == 0
	}
	f.server.Add(group, gone...)
	f.cycle()

	_, visible, err := f.store.Search(store.Query{Limit: 10})
	f.check(err)
	if len(visible) != 1 || visible[0].Name != "debian-12" || visible[0].Checked == 0 || strings.Join(visible[0].Contents, "") != "debian-12.iso" {
		t.Errorf("%+v", visible)
	}
	if nfo, _ := f.store.NFO(visible[0].ID); nfo != "Hello" {
		t.Errorf("NFO %q", nfo)
	}
	_, junk, err := f.store.Search(store.Query{Limit: 10, Junk: true, Sort: "name", Ascending: true})
	f.check(err)
	if len(junk) != 2 || junk[0].Junk[0].Name != "password" || junk[1].Junk[0].Name != "unavailable" {
		t.Errorf("%+v", junk)
	}
}

func TestLateArticlesAreFetchedAgain(t *testing.T) {
	f := setup(t, 0)
	f.server.Add(group, fakes.Post{Subject: "x"})
	f.cycle() // set the cursors
	posts := fakes.Upload("", fakes.Volumes("debian-12", 2), 10, 0)
	for i := range posts {
		posts[i].Number = int64(i + 2)
	}
	f.server.Add(group, append(append([]fakes.Post{}, posts[:5]...), posts[9:]...)...) // 7–10 are still missing
	f.cycle()
	if f.visible() != 0 {
		t.Fatal("incomplete release is visible")
	}
	f.server.Add(group, posts[5:9]...)
	f.cycle() // still waiting
	if f.visible() != 0 {
		t.Fatal("too early")
	}
	f.check(f.store.ExpediteRetries(false))
	f.cycle()
	if f.visible() != 1 {
		t.Error("articles that came later are missing")
	}
	if due, _ := f.store.DueRetries(false, 10); len(due) != 0 {
		t.Errorf("%+v", due)
	}
}

// If another machine of the provider answers that does not have the new posts yet,
// the whole range is empty. They must not get lost in that case either.
func TestNewPostsMayArriveLateAltogether(t *testing.T) {
	f := setup(t, 0)
	f.server.Add(group, fakes.Post{Subject: "x"})
	f.cycle()
	f.server.Behind = 2
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 2), 10, 0)...)
	f.cycle()
	f.server.Behind = 0
	f.check(f.store.ExpediteRetries(false))
	f.cycle()
	if n := f.visible(); n != 1 {
		t.Errorf("%d releases", n)
	}
}

func TestBrokenRangeDoesNotBlockTheRest(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 0)...)
	f.server.Add(group, fakes.Post{Number: batchSize + 1, Subject: "x"})
	f.server.Refuse = "2-10001"
	if status := f.cycle(); !status.Error.Empty() {
		t.Error(status.Error)
	}
	f.server.Refuse = ""
	if g := f.group(group); g.Low != 1 || f.visible() != 0 {
		t.Errorf("%+v", g)
	}
	f.check(f.store.ExpediteRetries(true))
	f.cycle()
	if f.visible() != 1 {
		t.Error("deferred range was not fetched")
	}
}

// ───────────── Jobs ─────────────

func TestNewAndOldKeepTheirOwnPosition(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 48*time.Hour)...)
	f.run(Live)
	if g := f.group(group); g.High != 40 || g.Low != 41 || f.visible() != 0 {
		t.Errorf("after new posts: %+v", g)
	}
	f.server.Add(group, fakes.Upload("", fakes.Volumes("ubuntu-24", 2), 10, 0)...)
	f.run(Backfill)
	if g := f.group(group); g.High != 40 || g.Low != 1 || g.LastBackfill == 0 || f.visible() != 1 {
		t.Errorf("after the backfill: %+v", g)
	}
	f.run(Live)
	if g := f.group(group); g.High != 60 || g.Low != 1 || f.visible() != 2 {
		t.Errorf("at the end: %+v", g)
	}
}

func TestRenumberingDuringBackfillWins(t *testing.T) {
	f := setup(t, 7)
	f.check(f.store.SetCursor(store.Group{Name: group, Low: 500, High: 900}))
	f.check(f.store.SetCursor(store.Group{Name: group, Low: 11, High: 10})) // the other job has just set this
	_, err := f.store.Ingest(group, store.Mark{Backfill: true, From: 500, Position: 400}, nil)
	if err != store.ErrMoved || f.group(group).Low != 11 {
		t.Errorf("%v %+v", err, f.group(group))
	}
}

func TestBackfillStopsAtItsLimits(t *testing.T) {
	cases := map[string]struct {
		jobs   func(*store.Jobs)
		choice store.GroupChoice
		limits *Limits
		low    int64
	}{
		"no limit":           {low: 1},
		"headers":            {jobs: func(j *store.Jobs) { j.BackfillHeaders = 15_000 }, low: 4*batchSize + 1 - 15_000},
		"days":               {jobs: func(j *store.Jobs) { j.BackfillRunDays = 12 }, low: batchSize + 1},
		"own limit":          {choice: store.GroupChoice{BackfillHeaders: 5_000}, low: 4*batchSize + 1 - 5_000},
		"given at the start": {jobs: func(j *store.Jobs) { j.BackfillHeaders = 5 }, limits: &Limits{Headers: 20_000}, low: 2*batchSize + 1},
	}
	for name, c := range cases {
		f := setup(t, 365)
		for i, age := range []time.Duration{90, 20, 10, 5} { // one batch each
			f.server.Add(group, fakes.Post{Number: int64(i*batchSize + 1), Subject: "x", Age: age * 24 * time.Hour},
				fakes.Post{Number: int64((i + 1) * batchSize), Subject: "x", Age: age * 24 * time.Hour})
		}
		if c.jobs != nil {
			f.jobs(c.jobs)
		}
		c.choice.Name, c.choice.Enabled, c.choice.BackfillDays = group, true, 365
		f.check(f.store.UpdateGroup(c.choice))
		f.run(Live)
		if c.limits != nil {
			f.check(f.scanner.Start(Backfill, c.limits))
		}
		f.run(Backfill)
		if g := f.group(group); g.Low != c.low {
			t.Errorf("%s: read down to %d instead of %d", name, g.Low, c.low)
		}
	}
}

func TestWhatHoldsBackAJob(t *testing.T) {
	f := setup(t, 7)
	defer func(before func() float64) { systemLoad = before }(systemLoad)
	load := 0.0
	systemLoad = func() float64 { return load }
	hour := func(offset int) string { return time.Now().Add(time.Duration(offset) * time.Hour).Format("15:04") }
	expect := func(step string, connections map[string]int, held map[string]string) {
		t.Helper()
		for _, name := range []string{Live, Backfill, Check} {
			j, _ := f.scanner.job(name)
			if n, reason, _ := f.scanner.allowance(j); reason != held[name] || reason == "" && n != connections[name] {
				t.Errorf("%s, %s: %d connections, %q", step, name, n, reason)
			}
		}
	}
	usual := map[string]int{Live: 0, Backfill: 4, Check: 2}
	expect("Ruhe", usual, nil)

	f.jobs(func(j *store.Jobs) { j.MaxLoad = 2 })
	load = 3
	expect("Last", usual, map[string]string{Backfill: heldLoad, Check: heldLoad})
	load = 0

	f.scanner.Playback("wohnzimmer", true, time.Hour)
	f.scanner.Playback("kitchen", true, time.Hour)
	expect("Wiedergabe", usual, map[string]string{Backfill: heldPlayback, Check: heldPlayback})
	f.scanner.Playback("kitchen", false, 0)
	expect("one of two ends", usual, map[string]string{Backfill: heldPlayback, Check: heldPlayback})
	f.jobs(func(j *store.Jobs) { j.BusyConnections = 1 })
	expect("gedrosselt", map[string]int{Live: 0, Backfill: 1, Check: 1}, nil)
	f.scanner.Playback("wohnzimmer", true, -time.Second)
	expect("end was never reported", usual, nil)

	f.jobs(func(j *store.Jobs) { j.BackfillFrom, j.BackfillUntil = hour(2), hour(4) })
	expect("outside of the window", usual, map[string]string{Backfill: heldWindow})
	f.jobs(func(j *store.Jobs) { j.BackfillFrom, j.BackfillUntil = hour(-1), hour(1) })
	expect("in the window", usual, nil)

	f.check(f.scanner.Pause(Live, 0))
	f.check(f.scanner.Pause(Backfill, time.Hour))
	expect("by hand", usual, map[string]string{Live: heldPaused, Backfill: heldPaused})
	f.check(f.scanner.Resume(Live))
	f.check(f.scanner.Start(Backfill, nil))
	expect("fortgesetzt", usual, nil)
	if err := f.scanner.Pause("quatsch", 0); err != ErrUnknownJob {
		t.Error(err)
	}
	f.check(f.store.UpdateGroup(store.GroupChoice{Name: group}))
	expect("no active group", usual, map[string]string{Live: heldOff, Backfill: heldOff, Check: heldOff})
}

// Anyone who starts jobs with cron does not want them to run at every restart of the
// container or after every changed setting.
func TestJobsOnDemandWaitForTheirCall(t *testing.T) {
	f := setup(t, 7)
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 4), 10, 0)...)
	f.jobs(func(j *store.Jobs) { j.Live.Minutes, j.Backfill.Minutes, j.Check.Minutes = 0, 0, 0 })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.scanner.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	wait := func(name string, ran bool) {
		t.Helper()
		j, _ := f.scanner.job(name)
		for deadline := time.Now().Add(400 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if st := j.snapshot(); ran && st.LastRun > 0 && !st.Running {
				return
			}
		}
		if st := j.snapshot(); ran || st.LastRun > 0 {
			t.Errorf("%s: %+v", name, st)
		}
	}
	wait(Live, false)
	f.scanner.Restart()
	for _, name := range []string{Live, Backfill, Check} {
		wait(name, false)
	}
	f.check(f.scanner.Start(Live, nil))
	wait(Live, true)
	wait(Backfill, false)
	f.check(f.scanner.Start(Backfill, nil))
	wait(Backfill, true)
	if n := f.visible(); n != 1 {
		t.Errorf("%d releases", n)
	}
}

func TestWindowMayCrossMidnight(t *testing.T) {
	at := func(clock string) time.Time {
		now, _ := time.Parse("2006-01-02 15:04", "2026-12-27 "+clock)
		return now
	}
	for clock, want := range map[string]bool{"21:59": false, "22:00": true, "23:30": true, "03:00": true, "06:00": false, "12:00": false} {
		if open, _ := window("22:00", "06:00", at(clock)); open != want {
			t.Errorf("%s: %v", clock, open)
		}
	}
	if _, next := window("22:00", "06:00", at("12:15")); next.Format("02 15:04") != "27 22:00" {
		t.Error(next)
	}
	if open, _ := window("", "", at("12:00")); !open {
		t.Error("closed without a window")
	}
}

func TestFailuresWaitLongerEachTime(t *testing.T) {
	f := setup(t, 7)
	f.connect("not-the-one")
	j, _ := f.scanner.job(Live)
	var waits []time.Duration
	for range 8 {
		f.run(Live)
		waits = append(waits, j.pause(f.store.Settings().Jobs))
	}
	if waits[0] != time.Minute || waits[1] != 2*time.Minute || waits[7] != time.Hour {
		t.Errorf("%v", waits)
	}
	f.connect("secret")
	f.server.Add(group, fakes.Post{Subject: "x"})
	if status := f.run(Live); status.Failures != 0 || j.pause(f.store.Settings().Jobs) != 10*time.Minute {
		t.Errorf("%+v", status)
	}
}

// Everything together in real operation: the backfill keeps to its share, gives way
// at once when a playback starts and goes on afterwards, while new posts are read
// all along.
func TestJobsRunSideBySide(t *testing.T) {
	f := setup(t, 365)
	f.jobs(func(j *store.Jobs) { j.Live = store.Pace{}; j.Backfill = store.Pace{Minutes: 1, Connections: 2} })
	f.server.Delay = 10 * time.Millisecond
	f.server.Add(group, fakes.Post{Number: 1, Subject: "x"}, fakes.Post{Number: 200 * batchSize, Subject: "x"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.scanner.Run(ctx); close(done) }()
	wait := func(what string, reached func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !reached(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, f.scanner.Status())
			}
		}
	}
	backfill := func() Status { j, _ := f.scanner.job(Backfill); return j.snapshot() }
	f.check(f.scanner.Start(Live, nil)) // new posts are only read on demand here
	wait("backfill does not start", func() bool { return backfill().Phase == "backfill" && backfill().Done > 0 })
	if status := backfill(); status.Connections != 2 {
		t.Errorf("%+v", status)
	}
	if err := f.scanner.Start(Backfill, nil); err != ErrRunning {
		t.Errorf("runs twice: %v", err)
	}
	f.scanner.Playback("wohnzimmer", true, time.Hour)
	wait("playback does not pause", func() bool { return backfill().Held == heldPlayback })
	low := f.group(group).Low
	f.server.Peak()
	f.server.Add(group, fakes.Upload("", fakes.Volumes("debian-12", 2), 10, 0)...)
	f.check(f.scanner.Start(Live, nil))
	wait("new posts are not read", func() bool { return f.group(group).High == 200*batchSize+20 })
	if now := f.group(group).Low; now != low {
		t.Errorf("backfill kept going: %d instead of %d", now, low)
	}
	f.scanner.Playback("wohnzimmer", false, 0)
	wait("backfill does not go on", func() bool { return f.group(group).Low < low })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("jobs do not stop")
	}
}
