package store

import (
	"time"
)

// Waiting times before the next attempt; after that the range counts as lost.
var retryDelays = []time.Duration{10 * time.Minute, time.Hour, 6 * time.Hour}

// Retry is a range that is to be requested again. New posts and backfill have
// separate queues, so that old gaps do not hold anything up.
type Retry struct {
	id        int64
	Group     string
	Low, High int64
	Backfill  bool
	attempts  int
}

func (s *Store) AddRetry(group string, low, high int64, backfill bool) error {
	_, err := s.db.exec("INSERT INTO retries (grp, low, high, backfill, due) VALUES (?, ?, ?, ?, ?)",
		group, low, high, backfill, time.Now().Add(retryDelays[0]).Unix())
	return err
}

func (s *Store) DueRetries(backfill bool, limit int) (list []Retry, err error) {
	err = s.db.each(func(scan func(...any) error) error {
		var r Retry
		err := scan(&r.id, &r.Group, &r.Low, &r.High, &r.Backfill, &r.attempts)
		list = append(list, r)
		return err
	}, "SELECT id, grp, low, high, backfill, attempts FROM retries WHERE backfill = ? AND due <= ? ORDER BY due LIMIT ?", backfill, time.Now().Unix(), limit)
	return list, err
}

// ExpediteRetries makes a queue due at once, for example after a start by hand.
func (s *Store) ExpediteRetries(backfill bool) error {
	_, err := s.db.exec("UPDATE retries SET due = 0 WHERE backfill = ?", backfill)
	return err
}

// FinishRetry removes the entry, or schedules the next attempt if something is still
// missing and attempts are left.
func (s *Store) FinishRetry(r Retry, complete bool) error {
	if r.attempts++; complete || r.attempts >= len(retryDelays) {
		_, err := s.db.exec("DELETE FROM retries WHERE id = ?", r.id)
		return err
	}
	_, err := s.db.exec("UPDATE retries SET attempts = ?, due = ? WHERE id = ?",
		r.attempts, time.Now().Add(retryDelays[r.attempts]).Unix(), r.id)
	return err
}
