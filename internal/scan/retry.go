package scan

import (
	"context"

	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

const (
	retriesPerRun = 200
	gapsPerBatch  = 50
)

// noteGaps remembers numbers missing among the new articles. Often they just have
// not arrived yet on the server that happened to answer.
func (s *Scanner) noteGaps(group string, b nntp.Batch) error {
	if b.Err != nil {
		return nil // the whole range goes to the queue
	}
	gaps := missingRanges(b)
	if len(gaps) > gapsPerBatch {
		return nil // only deleted posts leave that many holes
	}
	for _, gap := range gaps {
		if err := s.store.AddRetry(group, gap.Low, gap.High, false); err != nil {
			return err
		}
	}
	return nil
}

func missingRanges(b nntp.Batch) (gaps []nntp.Range) {
	expected := b.Low
	for _, a := range b.Articles {
		if a.Number > expected {
			gaps = append(gaps, nntp.Range{Low: expected, High: a.Number - 1})
		}
		expected = max(expected, a.Number+1)
	}
	if expected <= b.High {
		gaps = append(gaps, nntp.Range{Low: expected, High: b.High})
	}
	return gaps
}

// retry works through one of the two queues.
func (s *Scanner) retry(ctx context.Context, j *job, pool *nntp.Pool, backfill bool) error {
	due, err := s.store.DueRetries(backfill, retriesPerRun)
	if err != nil || len(due) == 0 {
		return err
	}
	j.begin("retry", "", int64(len(due)))
	for _, r := range due {
		b := nntp.Batch{Range: nntp.Range{Low: r.Low, High: r.High}}
		b.Articles, b.Err = pool.Overview(ctx, r.Group, b.Range)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(b.Articles) > 0 {
			if _, err := s.store.Ingest(r.Group, store.Mark{}, b.Articles); err != nil { // cursors stay where they are
				return err
			}
		}
		complete := b.Err == nil && int64(len(b.Articles)) == r.High-r.Low+1
		if err := s.store.FinishRetry(r, complete); err != nil {
			return err
		}
		j.progress(1, len(b.Articles))
	}
	return nil
}
