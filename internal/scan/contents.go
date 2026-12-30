package scan

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"newzdex/internal/check"
	"newzdex/internal/nntp"
	"newzdex/internal/parse"
	"newzdex/internal/store"
)

const checksAtOnce = 200

// process is the post-processing: check contents, find duplicates, clean up.
func (s *Scanner) process(ctx context.Context, j *job, pool *nntp.Pool) error {
	j.begin("upgrade", "", 0)
	if err := s.store.Recalculate(ctx, func(done, total int64) { j.update(func(st *Status) { st.Done, st.Total = done, total }) }); err != nil {
		return err
	}
	for {
		if time.Since(s.tidied) > tidyEvery { // the check can take hours, or be interrupted every few minutes
			if err := s.tidy(ctx, j); err != nil {
				return err
			}
		}
		if more, err := s.checkContents(ctx, j, pool); err != nil {
			return err
		} else if !more {
			return s.tidy(ctx, j)
		}
	}
}

const tidyEvery = 5 * time.Minute

func (s *Scanner) tidy(ctx context.Context, j *job) error {
	start := time.Now()
	j.begin("tidy", "", 0)
	if err := s.store.MarkDuplicates(); err != nil {
		return err
	}
	removed, err := s.store.Purge()
	if removed > 0 {
		log.Printf("Deleted %d filtered or old releases", removed)
	}
	if err != nil {
		return err
	}
	if err := s.shrink(ctx, j); err != nil {
		return err
	}
	slow(start, "Cleaning up")
	s.tidied = time.Now()
	return nil
}

// slow leaves a trace in the log if something takes unusually long.
func slow(start time.Time, what string) {
	if took := time.Since(start); took > time.Minute {
		log.Printf("%s took %s", what, took.Round(time.Second))
	}
}

// shrink keeps the index within its maximum size.
func (s *Scanner) shrink(ctx context.Context, j *job) error {
	j.begin("tidy", "", 0)
	removed, err := s.store.Shrink(ctx)
	if removed > 0 {
		log.Printf("The index was full, removed %d releases", removed)
	}
	return err
}

// checkContents checks the next releases, newest first, and reports whether there
// was anything left to do.
func (s *Scanner) checkContents(ctx context.Context, j *job, pool *nntp.Pool) (worked bool, err error) {
	if !s.store.Settings().Filter.CheckContents {
		return false, nil
	}
	releases, err := s.store.Unchecked(checksAtOnce)
	if err != nil || len(releases) == 0 {
		return false, err
	}
	j.begin("check", "", int64(len(releases)))
	spent := &costs{}
	defer func(start time.Time) { slow(start, "Checking "+spent.String()) }(time.Now())

	queue := make(chan store.Release)
	go func() {
		defer close(queue)
		for _, r := range releases {
			select {
			case queue <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	var workers sync.WaitGroup
	var firstProblem sync.Once // without access to articles they all fail alike
	var broken atomic.Pointer[error]
	for range pool.Size() {
		workers.Go(func() {
			for r := range queue {
				problem, err := s.checkRelease(ctx, pool, r, spent)
				if problem != nil && ctx.Err() == nil {
					firstProblem.Do(func() { log.Printf("Check of %s: %v", r.Name, problem) })
				}
				if err != nil {
					broken.Store(&err)
				}
				j.progress(1, 0)
			}
		})
	}
	workers.Wait()
	if err := broken.Load(); err != nil && ctx.Err() == nil {
		return false, *err
	}
	return true, ctx.Err()
}

// checkRelease checks a release. problem means that it gets another turn later, err
// comes from the database.
func (s *Scanner) checkRelease(ctx context.Context, pool *nntp.Pool, r store.Release, spent *costs) (problem, err error) {
	start := time.Now()
	files, err := s.store.Files(r.ID)
	if err != nil {
		return nil, err
	}
	input := make([]check.File, len(files))
	for i, f := range files {
		segments, err := s.store.Segments(f)
		if err != nil {
			return nil, err
		}
		input[i] = check.File{Name: f.Name, Size: f.Size, Segments: segments}
	}
	spent.reading.since(start)
	var result store.CheckResult
	start = time.Now()
	err = pool.Use(ctx, func(c *nntp.Client) (err error) {
		spent.waiting.since(start)
		result, err = check.Release(ctx, timed{c, spent}, r.Name, input)
		start = time.Now()
		return err
	})
	if ctx.Err() != nil {
		return ctx.Err(), nil // interrupted, gets another turn next time
	}
	if err != nil {
		return err, s.store.PostponeCheck(r.ID)
	}
	start = time.Now()
	err = s.store.SaveCheck(r.ID, result, check.Flags)
	spent.saving.since(start)
	spent.releases.Add(1)
	if result.Findings&parse.Unavailable != 0 {
		spent.gone.Add(1)
	}
	return nil, err
}

// costs shows what the checks spend their time on. Whether the provider, the shared
// connections or the database is slow cannot be told apart from the outside.
type costs struct {
	releases, gone                                atomic.Int64
	reading, waiting, asking, downloading, saving duration
	asked, downloaded                             atomic.Int64
}

type duration struct{ atomic.Int64 }

func (d *duration) since(start time.Time) { d.Add(int64(time.Since(start))) }

func (c *costs) String() string {
	n := max(c.releases.Load(), 1)
	each := func(d *duration) time.Duration { return time.Duration(d.Load() / n).Round(10 * time.Millisecond) }
	return fmt.Sprintf("%d releases, %d of them gone (each: %s reading the index, %s waiting for a connection, %s asking for %d articles, %s downloading %.1f, %s saving)",
		c.releases.Load(), c.gone.Load(), each(&c.reading), each(&c.waiting), each(&c.asking), c.asked.Load()/n, each(&c.downloading), float64(c.downloaded.Load())/float64(n), each(&c.saving))
}

// timed is a connection that keeps an eye on the clock.
type timed struct {
	check.Source
	spent *costs
}

func (t timed) Missing(messageIDs []string) ([]string, error) {
	defer t.spent.asking.since(time.Now())
	t.spent.asked.Add(int64(len(messageIDs)))
	return t.Source.Missing(messageIDs)
}

func (t timed) Body(messageID string) ([]byte, error) {
	defer t.spent.downloading.since(time.Now())
	t.spent.downloaded.Add(1)
	return t.Source.Body(messageID)
}
