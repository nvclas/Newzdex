package store

import (
	"context"
	"log"
	"strings"
	"time"

	"newzdex/internal/i18n"
)

// The index may grow as large as configured. When it is full, what was filtered
// out goes first, then the oldest releases, and the backfill stops.
//
// Deleting does not make a PostgreSQL file smaller, it leaves free space for new
// data. What counts is therefore the space in use: size minus free space.

const (
	almostFull = 0.90 // from here on the backfill stops, otherwise what it brings would have to go right away
	afterwards = 0.95 // this full is the index after cleaning up
	oversized  = 1.15 // above this, free space is returned to the system
)

// ErrFull means that the maximum size is reached and cannot be kept without giving
// up reading.
var ErrFull = i18n.E("error.index_full")

// bigTables are the tables that grow with the index.
var bigTables = []string{"packs", "files", "releases", "release_days", "nfos"}

func (s *Store) limit() int64 { return int64(s.Settings().General.MaxIndexGB * 1e9) }

func (s *Store) databaseSize() (size int64, err error) {
	err = s.db.row("SELECT pg_database_size(current_database())").Scan(&size)
	return size, err
}

// used is the space in use. The free space is known from the records that VACUUM
// keeps.
func (s *Store) used() (int64, error) {
	size, err := s.databaseSize()
	if err != nil || !s.measures {
		return size, err
	}
	var free int64
	err = s.db.row("SELECT coalesce(sum(f.avail), 0)::bigint FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, pg_freespace(c.oid) f" +
		" WHERE c.relkind IN ('r', 'i', 't') AND n.nspname IN (current_schema(), 'pg_toast')").Scan(&free)
	return size - free, err
}

// Full tells whether there is no more room for older posts.
func (s *Store) Full() (bool, error) {
	limit := s.limit()
	if limit == 0 {
		return false, nil
	}
	size, err := s.databaseSize()
	if err != nil || float64(size) < almostFull*float64(limit) {
		return false, err // the more accurate measurement takes longer
	}
	used, err := s.used()
	return float64(used) >= almostFull*float64(limit), err
}

// Shrink keeps the index within its maximum size and returns how many releases had to go
// for that.
func (s *Store) Shrink(ctx context.Context) (removed int64, err error) {
	limit := s.limit()
	if limit == 0 {
		return 0, nil
	}
	size, err := s.databaseSize()
	if err != nil || size <= limit {
		return 0, err
	}
	if !s.measures {
		return 0, ErrFull
	}
	if !s.shrinking.TryLock() { // another job is at it already
		return 0, nil
	}
	defer s.shrinking.Unlock()
	used, err := s.used()
	if err != nil {
		return 0, err
	}
	goal := int64(afterwards * float64(limit))
	if used > limit { // rewritten and deleted rows count as used until VACUUM has seen them
		if err := s.vacuum("VACUUM (TRUNCATE FALSE)"); err != nil {
			return 0, err
		}
		if used, err = s.used(); err != nil {
			return 0, err
		}
	}
	if used > limit {
		for used > goal && ctx.Err() == nil {
			n, err := s.evict(ctx, used-goal)
			if removed += n; err != nil || n == 0 {
				return removed, err
			}
			if err := s.vacuum("VACUUM (TRUNCATE FALSE)"); err != nil {
				return removed, err
			}
			if used, err = s.used(); err != nil {
				return removed, err
			}
		}
	}
	if float64(size) > oversized*float64(limit) && ctx.Err() == nil { // for example when the limit was lowered
		log.Print("The database is returning free space, the index pauses until then")
		s.mu.Lock()
		defer s.mu.Unlock()
		return removed, s.vacuum("VACUUM (FULL)")
	}
	return removed, nil
}

// evict deletes about this many bytes, first filtered releases that no longer grow,
// then the oldest.
func (s *Store) evict(ctx context.Context, bytes int64) (removed int64, err error) {
	junk, args := junkClause(s.Settings().Filter)
	for _, choice := range []struct {
		where string
		args  []any
		good  bool
	}{{junk + " AND r.updated < ?", append(args, time.Now().Unix()-day), false}, {"NOT r.approved", nil, true}, {"TRUE", nil, true}} {
		for bytes > 0 && ctx.Err() == nil {
			var ids []int64
			var latest int64
			if err := s.db.each(func(scan func(...any) error) error {
				var id, stored, posted int64
				if err := scan(&id, &stored, &posted); err != nil || bytes <= 0 {
					return err
				}
				ids, bytes, latest = append(ids, id), bytes-stored, max(latest, posted)
				return nil
			}, "SELECT r.id, r.stored, r.posted FROM releases r WHERE "+choice.where+" ORDER BY r.posted, r.id LIMIT ?", append(choice.args, deleteAtOnce)...); err != nil {
				return removed, err
			}
			if len(ids) == 0 {
				break
			}
			n, err := s.deleteReleases(ids, nil)
			if removed += n; err != nil {
				return removed, err
			}
			if choice.good {
				if _, err := s.db.exec("UPDATE groups SET evicted = TRUE, low_date = greatest(low_date, ?)", latest); err != nil {
					return removed, err
				}
			}
		}
	}
	return removed, nil
}

func (s *Store) vacuum(command string) error {
	_, err := s.db.exec(command + " " + strings.Join(bigTables, ", "))
	return err
}
