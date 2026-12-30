// Package scan keeps the index up to date. Reading new posts, reading backwards and
// checking are separate jobs, see job.go.
package scan

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

var (
	ErrUnknownJob = errors.New("no such job")
	ErrRunning    = errors.New("the job is already running")
)

// TitleFinder looks up films and series. progress reports how far it is.
type TitleFinder interface {
	Update(ctx context.Context, progress func(done, total int64)) error
}

type Scanner struct {
	store  *store.Store
	jobs   []*job
	tidied time.Time // when the check last cleaned up, only the check uses it

	mu        sync.Mutex
	provider  access
	checker   access
	playbacks map[string]time.Time // source -> latest end
}

func New(s *store.Store, titles TitleFinder) *Scanner {
	scanner := &Scanner{store: s, playbacks: map[string]time.Time{}}
	add := func(name string, pace func(store.Jobs) store.Pace, run func(context.Context, *job, *nntp.Pool) error) {
		scanner.jobs = append(scanner.jobs, &job{name: name, pace: pace, run: run, wake: make(chan struct{}, 1), status: Status{Name: name}})
	}
	add(Live, func(j store.Jobs) store.Pace { return j.Live }, scanner.readNew)
	add(Backfill, func(j store.Jobs) store.Pace { return j.Backfill }, scanner.readOld)
	add(Check, func(j store.Jobs) store.Pace { return j.Check }, scanner.process)
	add(Titles, func(store.Jobs) store.Pace { return store.Pace{Minutes: 5} }, func(ctx context.Context, j *job, _ *nntp.Pool) error {
		j.begin("titles", "", 0)
		return titles.Update(ctx, func(done, total int64) { j.update(func(st *Status) { st.Done, st.Total = done, total }) })
	})
	return scanner
}

// Run works until ctx ends.
func (s *Scanner) Run(ctx context.Context) {
	var loops sync.WaitGroup
	for _, j := range s.jobs {
		loops.Go(func() { s.loop(ctx, j) })
	}
	loops.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, used := range []access{s.provider, s.checker} {
		if used.Pool != nil {
			used.Close()
		}
	}
}

// Status returns the state of all jobs.
func (s *Scanner) Status() (list []Status) {
	for _, j := range s.jobs {
		list = append(list, j.snapshot())
	}
	return list
}

func (s *Scanner) job(name string) (*job, error) {
	i := slices.IndexFunc(s.jobs, func(j *job) bool { return j.name == name })
	if i < 0 {
		return nil, ErrUnknownJob
	}
	return s.jobs[i], nil
}

// Start triggers a run, even outside of the time window and despite a pause. limits
// replaces the configured limits for this one run.
func (s *Scanner) Start(name string, limits *Limits) error {
	j, err := s.job(name)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.Running {
		return ErrRunning
	}
	j.forced, j.limits, j.paused = true, limits, time.Time{}
	if name != Titles {
		if err := s.store.ExpediteRetries(name == Backfill); err != nil {
			return err
		}
	}
	j.trigger()
	return nil
}

// Pause stops a job; duration 0 until further notice.
func (s *Scanner) Pause(name string, duration time.Duration) error {
	until := forever
	if duration > 0 {
		until = time.Now().Add(duration)
	}
	return s.hold(name, until)
}

func (s *Scanner) Resume(name string) error { return s.hold(name, time.Time{}) }

func (s *Scanner) hold(name string, until time.Time) error {
	j, err := s.job(name)
	if err != nil {
		return err
	}
	j.mu.Lock()
	j.paused = until
	j.mu.Unlock()
	j.interrupt()
	return nil
}

// Restart begins all jobs again with the new settings.
func (s *Scanner) Restart() {
	for _, j := range s.jobs {
		j.interrupt()
	}
}

// Playback reports that a playback has started or ended somewhere. While one is
// running, backfill and checks hold back. If the end is never reported, for example
// because a player crashed, it counts as ended after duration.
func (s *Scanner) Playback(source string, active bool, duration time.Duration) {
	s.mu.Lock()
	if active {
		s.playbacks[source] = time.Now().Add(duration)
	} else {
		delete(s.playbacks, source)
	}
	s.mu.Unlock()
	for _, j := range s.jobs {
		if j.name == Backfill || j.name == Check {
			allowed, held, _ := s.allowance(j)
			if st := j.snapshot(); st.Running && (held != "" || allowed != st.Connections) || !st.Running && st.Held != "" {
				j.interrupt()
			}
		}
	}
}

// Playbacks returns the playbacks that are running.
func (s *Scanner) Playbacks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []string{}
	for source, end := range s.playbacks {
		if time.Now().Before(end) {
			list = append(list, source)
		} else {
			delete(s.playbacks, source)
		}
	}
	slices.Sort(list)
	return list
}

func (s *Scanner) busy() (busy bool, last time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, end := range s.playbacks {
		if time.Now().Before(end) && end.After(last) {
			busy, last = true, end
		}
	}
	return busy, last
}

func (s *Scanner) configured(settings *store.Settings) bool {
	if settings.Provider.Host == "" {
		return false
	}
	groups, err := s.store.Groups()
	return err != nil || slices.ContainsFunc(groups, func(g store.Group) bool { return g.Enabled })
}

// access is a server and the connections to it.
type access struct {
	*nntp.Pool
	config nntp.Config
}

// connections returns those of a job. All jobs share them, only the check can have a
// server of its own.
func (s *Scanner) connections(name string) *nntp.Pool {
	settings := s.store.Settings()
	config, used := settings.Provider, &s.provider
	if name == Check && settings.Checker.Host != "" {
		config, used = settings.Checker, &s.checker
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if used.Pool == nil || used.config != config {
		if used.Pool != nil {
			go used.Close() // waits for the last requests to the previous server
		}
		*used = access{nntp.NewPool(config), config}
	}
	return used.Pool
}

// Resting is the number of connections that stay unused because the server did not
// accept any more.
func (s *Scanner) Resting() (count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, used := range []access{s.provider, s.checker} {
		if used.Pool != nil {
			count += used.Resting()
		}
	}
	return count
}
