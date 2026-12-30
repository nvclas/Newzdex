package scan

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

const (
	batchSize       = 10_000
	backfillBatches = 20 // this many batches per group, then it is the next one's turn
)

// readNew fetches what was added in all groups since the last run.
func (s *Scanner) readNew(ctx context.Context, j *job, pool *nntp.Pool) error {
	// Otherwise the post-processing takes care of it, but that may be paused
	if err := s.shrink(ctx, j); err != nil {
		return err
	}
	if err := s.forEach(ctx, false, func(g *store.Group) error { return s.forward(ctx, j, pool, g) }); err != nil {
		return err
	}
	return s.retry(ctx, j, pool, false)
}

func (s *Scanner) forward(ctx context.Context, j *job, pool *nntp.Pool, g *store.Group) error {
	first, last, err := pool.Group(ctx, g.Name)
	if err != nil {
		return err
	}
	if last <= 0 || last < first {
		return nil
	}
	if g.High > 0 && last < g.High {
		if anew, err := s.renumbered(ctx, pool, g, first, last); err != nil || !anew {
			return err
		}
		log.Printf("%s: server has renumbered the group, starting over", g.Name)
	}
	if g.High == 0 || last < g.High {
		// New group: go forward from here, the backfill gets the older posts
		if err := s.store.SetCursor(store.Group{Name: g.Name, Low: last + 1, High: last}); err != nil {
			return err
		}
		if backfill, _ := s.job(Backfill); g.BackfillDays > 0 {
			backfill.trigger()
		}
		return nil
	}
	next := max(g.High+1, first)
	return s.pull(ctx, j, pool, g.Name, false, last-next+1, func() (nntp.Range, bool) {
		r := nntp.Range{Low: next, High: min(next+batchSize-1, last)}
		next = r.High + 1
		return r, r.Low <= last
	}, func(b nntp.Batch) (store.Mark, bool, error) {
		return store.Mark{Position: b.High}, true, s.noteGaps(g.Name, b)
	})
}

// renumbered tells why the highest number has dropped. Usually only the latest posts
// were withdrawn, then everything up to last is old. If the server counts anew, the
// posts there arrived after the last run.
func (s *Scanner) renumbered(ctx context.Context, pool *nntp.Pool, g *store.Group, first, last int64) (bool, error) {
	articles, err := pool.Overview(ctx, g.Name, nntp.Range{Low: max(first, last-99), High: last})
	if err != nil || len(articles) == 0 {
		return false, err
	}
	return oldestDate(articles) >= g.LastScan, nil
}

// allotment is what a group may still read in one run.
type allotment struct {
	headers int64 // -1 = unlimited
	oldest  int64 // no further back than this, 0 = does not matter
}

// readOld extends the index into the past, piece by piece and group by group, until
// everything is read or a limit of this run is reached.
func (s *Scanner) readOld(ctx context.Context, j *job, pool *nntp.Pool) error {
	if err := s.retry(ctx, j, pool, true); err != nil {
		return err
	}
	settings := s.store.Settings()
	jobs := settings.Jobs
	limits := Limits{jobs.BackfillHeaders, jobs.BackfillRunDays, jobs.BackfillRunMinutes}
	j.mu.Lock()
	if j.limits != nil {
		limits = *j.limits
	}
	j.mu.Unlock()
	started, budget := time.Now(), limits.Headers
	expired := func() bool {
		return limits.Headers > 0 && budget <= 0 || limits.Minutes > 0 && time.Since(started) >= time.Duration(limits.Minutes)*time.Minute
	}
	allotments := map[string]*allotment{}

	for more := true; more && !expired(); {
		more = false
		if err := s.forEach(ctx, true, func(g *store.Group) error {
			if full, err := s.store.Full(); err != nil {
				return err
			} else if full {
				return errFull
			}
			if !g.Error.Empty() || expired() || !g.NeedsBackfill(settings.General.RetentionDays) {
				return errNothing
			}
			own := allotments[g.Name]
			if own == nil {
				own = &allotment{headers: -1}
				if g.BackfillHeaders > 0 {
					own.headers = g.BackfillHeaders
				}
				if limits.Days > 0 {
					from := g.LowDate
					if from == 0 {
						from = time.Now().Unix()
					}
					own.oldest = from - int64(limits.Days)*86400
				}
				allotments[g.Name] = own
			}
			if own.headers == 0 || own.oldest > 0 && g.LowDate > 0 && g.LowDate <= own.oldest {
				return errNothing
			}
			size := int64(backfillBatches * batchSize)
			if limits.Headers > 0 {
				size = min(size, budget)
			}
			if own.headers > 0 {
				size = min(size, own.headers)
			}
			more = true
			before := g.Low
			err := s.backward(ctx, j, pool, g, size, func() bool {
				return expired() || !g.NeedsBackfill(settings.General.RetentionDays) || own.oldest > 0 && g.LowDate <= own.oldest
			})
			read := before - g.Low
			budget -= read
			if own.headers > 0 {
				own.headers -= read
			}
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// backward reads at most size numbers further back and updates g along the way.
func (s *Scanner) backward(ctx context.Context, j *job, pool *nntp.Pool, g *store.Group, size int64, enough func() bool) error {
	first, _, err := pool.Group(ctx, g.Name)
	if err != nil {
		return err
	}
	if g.Low <= first {
		g.Exhausted = true
		_, err := s.store.Ingest(g.Name, store.Mark{Backfill: true, From: g.Low, Position: g.Low, Exhausted: true}, nil)
		return err
	}
	next := g.Low - 1
	stop := max(first, g.Low-size)
	err = s.pull(ctx, j, pool, g.Name, true, g.Low-stop, func() (nntp.Range, bool) {
		r := nntp.Range{Low: max(next-batchSize+1, stop), High: next}
		next = r.Low - 1
		return r, r.High >= stop
	}, func(b nntp.Batch) (store.Mark, bool, error) {
		mark := store.Mark{Backfill: true, From: g.Low, Position: b.Low, Exhausted: b.Low <= first}
		if len(b.Articles) > 0 {
			mark.Date = oldestDate(b.Articles)
			g.LowDate = mark.Date
		}
		g.Low, g.Exhausted = mark.Position, mark.Exhausted
		return mark, !enough(), nil
	})
	if errors.Is(err, store.ErrMoved) {
		return nil // next time, with the new cursor
	}
	return err
}

// oldestDate is the median date of the first 100 articles. A single one cannot be
// trusted, some posters have a wrong clock.
func oldestDate(articles []nntp.Article) int64 {
	dates := make([]int64, 0, 100)
	for _, a := range articles[:min(len(articles), cap(dates))] {
		dates = append(dates, a.Date)
	}
	slices.Sort(dates)
	return dates[len(dates)/2]
}

// pull loads ranges and stores each batch together with its new cursor. advance
// returns the cursor and says whether to go on. If a single range cannot be loaded,
// it goes to the queue instead of holding up everything after it.
func (s *Scanner) pull(ctx context.Context, j *job, pool *nntp.Pool, group string, backfill bool, total int64,
	next func() (nntp.Range, bool), advance func(nntp.Batch) (store.Mark, bool, error)) error {
	if total <= 0 {
		return nil
	}
	phase := "new"
	if backfill {
		phase = "backfill"
	}
	j.begin(phase, group, total)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for b := range pool.Fetch(ctx, group, next) {
		if b.Err != nil {
			if err := s.postpone(ctx, pool, b, group, backfill); err != nil {
				return err
			}
		}
		mark, more, err := advance(b)
		if err != nil {
			return err
		}
		if _, err := s.store.Ingest(group, mark, b.Articles); errors.Is(err, store.ErrMoved) {
			return err
		} else if err != nil {
			return fmt.Errorf("saving failed: %w", err)
		}
		j.progress(b.High-b.Low+1, len(b.Articles))
		if !more {
			return nil
		}
	}
	return ctx.Err()
}

// postpone defers a range that cannot be read. If the server does not answer at all
// any more, the range is not to blame and the error is passed on.
func (s *Scanner) postpone(ctx context.Context, pool *nntp.Pool, b nntp.Batch, group string, backfill bool) error {
	if ctx.Err() != nil || groupProblem(b.Err) {
		return b.Err
	}
	if _, _, err := pool.Group(ctx, group); err != nil {
		return err
	}
	log.Printf("%s: articles %d-%d cannot be read for now: %v", group, b.Low, b.High, b.Err)
	return s.store.AddRetry(group, b.Low, b.High, backfill)
}

// errNothing means that there was nothing to do in a group.
var errNothing = errors.New("nothing to do")

// forEach works on all active groups. A group with an error does not hold up the
// others; if the server cannot be reached, the run ends.
func (s *Scanner) forEach(ctx context.Context, backfill bool, action func(*store.Group) error) error {
	groups, err := s.store.Groups()
	if err != nil {
		return err
	}
	for _, g := range groups {
		if !g.Enabled {
			continue
		}
		err := action(&g)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == errNothing {
			continue
		}
		var problem i18n.Message
		if err != nil {
			if !groupProblem(err) {
				return err
			}
			log.Printf("%s: %v", g.Name, err)
			problem = Explain(err)
		}
		if err := s.store.Visited(g.Name, backfill, problem); err != nil {
			return err
		}
	}
	return nil
}
