package scan

import (
	"context"
	"errors"
	"log"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

// The jobs work independently of each other: each has its own interval, its own
// share of the connections and its own pause. At most one instance of each is
// running.
const (
	Live     = "live"     // read new posts
	Backfill = "backfill" // read backwards
	Check    = "check"    // check contents, find duplicates, clean up
	Titles   = "titles"   // ask film databases
)

// Reasons why a job is waiting although it would be its turn.
const (
	heldOff      = "off"      // not set up or switched off
	heldPaused   = "paused"   // by hand, through the API or a signal
	heldWindow   = "window"   // outside of its time window
	heldLoad     = "load"     // the machine is busy
	heldPlayback = "playback" // someone is watching something
	heldFull     = "full"     // the index has almost reached its maximum size
)

// Status describes a job for interface and API.
type Status struct {
	Name        string    `json:"name"`
	Running     bool      `json:"running"`
	Phase       string    `json:"phase"` // new, backfill, retry, check, titles, upgrade or empty
	Group       string    `json:"group"`
	Done        int64     `json:"done"`
	Total       int64     `json:"total"`
	PerSecond   int64     `json:"headers_per_second"`
	Connections int       `json:"connections"` // this many may be used by the current run
	Held        string    `json:"held"`        // why it is waiting: off, paused, window, load, playback or full
	HeldUntil   int64     `json:"held_until"`  // 0 = not known
	LastRun     int64     `json:"last_run"`
	NextRun     int64     `json:"next_run"` // 0 = only on demand
	Error       i18n.Text `json:"error"`
	Failures    int       `json:"failures"` // failures in a row, they determine the waiting time
}

// Limits restricts one run of the backfill, 0 means unlimited.
type Limits struct {
	Headers int64 `json:"headers"`
	Days    int   `json:"days"`
	Minutes int   `json:"minutes"`
}

type job struct {
	name string
	pace func(store.Jobs) store.Pace
	run  func(context.Context, *job, *nntp.Pool) error

	wake   chan struct{}
	mu     sync.Mutex
	status Status
	cancel context.CancelCauseFunc // ends the current run
	paused time.Time               // until then, forever = until further notice
	forced bool                    // started by hand, so regardless of the time window
	limits *Limits                 // apply only to the run that was started by hand
	since  time.Time
	count  int64
}

var (
	forever    = time.Unix(1<<40, 0)
	errChanged = errors.New("settings have changed")
	errFull    = errors.New("no room for older posts")
	watchEvery = 5 * time.Second // how often to check whether a job is still allowed to run
)

func (j *job) snapshot() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

func (j *job) update(change func(*Status)) {
	j.mu.Lock()
	change(&j.status)
	j.mu.Unlock()
}

func (j *job) begin(phase, group string, total int64) {
	j.update(func(st *Status) { st.Phase, st.Group, st.Done, st.Total = phase, group, 0, total })
}

// progress counts progress and headers read.
func (j *job) progress(done int64, headers int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Done += done
	j.count += int64(headers)
	j.status.PerSecond = int64(float64(j.count) / max(time.Since(j.since).Seconds(), 0.001))
}

func (j *job) trigger() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

// interrupt ends the current run, which goes on right away with the new settings.
// Finished batches are already stored.
func (j *job) interrupt() {
	j.mu.Lock()
	if j.cancel != nil {
		j.cancel(errChanged)
	}
	j.mu.Unlock()
	j.trigger()
}

// sleep waits and returns early when woken up. With pause 0 it waits only for that.
func (j *job) sleep(ctx context.Context, pause time.Duration) {
	var timer <-chan time.Time
	if pause > 0 {
		timer = time.After(pause)
	}
	select {
	case <-timer:
	case <-j.wake:
	case <-ctx.Done():
	}
}

// loop keeps a job going until ctx ends.
func (s *Scanner) loop(ctx context.Context, j *job) {
	for ctx.Err() == nil {
		allowed, held, until := s.allowance(j)
		if held != "" {
			j.update(func(st *Status) { st.Held, st.HeldUntil, st.NextRun = held, stamp(until), 0 })
			j.sleep(ctx, watchEvery)
			continue
		}
		if !j.due(s.store.Settings().Jobs) {
			j.update(func(st *Status) { st.Held, st.HeldUntil, st.NextRun = "", 0, 0 })
			j.sleep(ctx, 0)
			continue
		}
		if s.once(ctx, j, allowed) {
			continue // the settings have changed
		}
		pause := j.pause(s.store.Settings().Jobs)
		j.update(func(st *Status) {
			if st.NextRun = 0; pause > 0 {
				st.NextRun = time.Now().Add(pause).Unix()
			}
		})
		j.sleep(ctx, pause)
	}
}

func stamp(t time.Time) int64 {
	if t.IsZero() || t.Equal(forever) {
		return 0
	}
	return t.Unix()
}

// due is false if a job only starts on demand and nobody asked for it.
func (j *job) due(settings store.Jobs) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.forced || j.pace(settings).Minutes > 0
}

// pause is the configured interval. After errors it starts at one minute and doubles
// up to one hour.
func (j *job) pause(settings store.Jobs) time.Duration {
	usual := time.Duration(j.pace(settings).Minutes) * time.Minute
	if failures := j.snapshot().Failures; failures > 0 && usual > 0 {
		return min(time.Minute<<min(failures-1, 10), time.Hour)
	}
	return usual
}

// once does one run and reports whether it ended because of changed settings.
func (s *Scanner) once(parent context.Context, j *job, allowed int) (changed bool) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	pool := s.connections(j.name)
	share := pool.Share(allowed)
	j.mu.Lock()
	j.cancel = cancel
	j.status = Status{Name: j.name, Running: true, LastRun: time.Now().Unix(), Connections: share.Size(), Failures: j.status.Failures}
	j.since, j.count = time.Now(), 0
	j.mu.Unlock()
	go s.watch(ctx, j, allowed, cancel)

	err := j.run(ctx, j, share)
	changed = errors.Is(context.Cause(ctx), errChanged)
	pool.CloseIdle() // what nobody needs right now belongs to other programs
	if changed || parent.Err() != nil {
		err = nil // interrupted on purpose
	}
	held := ""
	if errors.Is(err, errFull) {
		held, err = heldFull, nil
	}
	if err != nil {
		log.Printf("%s: %v", j.name, err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if check, _ := s.job(Check); (j.name == Live || j.name == Backfill) && j.count > 0 && s.store.Settings().Jobs.Check.Minutes > 0 {
		check.trigger() // check new releases without waiting for the next interval
	}
	if j.cancel = nil; !changed {
		j.forced, j.limits = false, nil
	}
	failures := 0
	if err != nil {
		failures = j.status.Failures + 1
	}
	var problem i18n.Message
	switch {
	case err != nil && j.name == Titles: // has nothing to do with the news server
		problem = i18n.From(err)
	case err != nil:
		problem = Explain(err)
	}
	j.status = Status{Name: j.name, LastRun: j.status.LastRun, PerSecond: j.status.PerSecond, Held: held, Error: i18n.Text{Message: problem}, Failures: failures}
	return changed
}

// watch ends a run as soon as it may no longer continue, or only with a different
// share, for example because a playback has started.
func (s *Scanner) watch(ctx context.Context, j *job, allowed int, cancel context.CancelCauseFunc) {
	for {
		select {
		case <-time.After(watchEvery):
			if now, held, _ := s.allowance(j); held != "" || now != allowed {
				cancel(errChanged)
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// allowance decides whether a job may run right now and with how many connections.
// Reading new posts takes only seconds, so nothing but an explicit pause holds it
// up.
func (s *Scanner) allowance(j *job) (connections int, held string, until time.Time) {
	settings := s.store.Settings()
	jobs := settings.Jobs
	j.mu.Lock()
	paused, forced, before := j.paused, j.forced, j.status.Held
	j.mu.Unlock()
	now := time.Now()
	switch {
	case now.Before(paused):
		return 0, heldPaused, paused
	case j.name == Titles && !settings.Metadata.Enabled, j.name != Titles && !s.configured(settings):
		return 0, heldOff, time.Time{}
	case j.name == Live, j.name == Titles:
		return j.pace(jobs).Connections, "", time.Time{}
	}
	if j.name == Backfill && !forced {
		if open, next := window(jobs.BackfillFrom, jobs.BackfillUntil, now); !open {
			return 0, heldWindow, next
		}
	}
	limit := jobs.MaxLoad
	if before == heldLoad {
		limit *= 0.8 // otherwise it would keep switching back and forth at the limit
	}
	if jobs.MaxLoad > 0 && systemLoad() > limit {
		return 0, heldLoad, time.Time{}
	}
	connections = j.pace(jobs).Connections
	if busy, last := s.busy(); busy {
		if jobs.BusyConnections == 0 {
			return 0, heldPlayback, last
		}
		if connections == 0 || connections > jobs.BusyConnections {
			connections = jobs.BusyConnections
		}
	}
	return connections, "", time.Time{}
}

// window checks a time window, which may also span midnight.
func window(from, until string, now time.Time) (open bool, next time.Time) {
	start, err := time.Parse("15:04", from)
	end, err2 := time.Parse("15:04", until)
	if err != nil || err2 != nil || start.Equal(end) {
		return true, time.Time{}
	}
	minutes := func(t time.Time) int { return t.Hour()*60 + t.Minute() }
	since := (minutes(now) - minutes(start) + 1440) % 1440
	length := (minutes(end) - minutes(start) + 1440) % 1440
	return since < length, now.Truncate(time.Minute).Add(time.Duration(1440-since) * time.Minute)
}

// systemLoad is the load of the last minute per processor core. In a container it is
// that of the whole machine.
var systemLoad = func() float64 {
	raw, _ := os.ReadFile("/proc/loadavg")
	first, _, _ := strings.Cut(string(raw), " ")
	load, _ := strconv.ParseFloat(first, 64)
	return load / float64(runtime.NumCPU())
}
