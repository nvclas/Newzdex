package store

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"newzdex/internal/i18n"
)

type Group struct {
	Name            string    `json:"name"`
	Enabled         bool      `json:"enabled"`
	BackfillDays    int       `json:"backfill_days"`
	BackfillHeaders int64     `json:"backfill_headers"` // at most this many per run, 0 = only the general limit
	Low             int64     `json:"low"`
	High            int64     `json:"high"`
	LowDate         int64     `json:"oldest"`
	Exhausted       bool      `json:"exhausted"`
	Evicted         bool      `json:"evicted"` // older posts had to go because the index was full
	Headers         int64     `json:"headers"`
	Dropped         int64     `json:"dropped"`
	LastScan        int64     `json:"last_scan"`
	Error           i18n.Text `json:"error"`
	LastBackfill    int64     `json:"last_backfill"`
	BackfillError   i18n.Text `json:"backfill_error"`
}

// GroupChoice is what can be configured for a group.
type GroupChoice struct {
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	BackfillDays    int    `json:"backfill_days"`
	BackfillHeaders int64  `json:"backfill_headers"`
}

func (c GroupChoice) check() error {
	if c.BackfillDays < 0 || c.BackfillHeaders < 0 {
		return i18n.E("error.negative_group")
	}
	return nil
}

// NeedsBackfill tells whether the index does not reach back far enough yet.
func (g Group) NeedsBackfill(retention int) bool {
	days := g.BackfillDays
	if retention > 0 {
		days = min(days, retention)
	}
	return g.Enabled && !g.Exhausted && !g.Evicted && g.Low > 0 && days > 0 &&
		(g.LowDate == 0 || g.LowDate > time.Now().Unix()-int64(days)*day)
}

func (s *Store) Groups() ([]Group, error) {
	groups := []Group{}
	err := s.db.each(func(scan func(...any) error) error {
		var g Group
		var problem, backfillProblem string
		err := scan(&g.Name, &g.Enabled, &g.BackfillDays, &g.BackfillHeaders, &g.Low, &g.High, &g.LowDate, &g.Exhausted, &g.Evicted,
			&g.Headers, &g.Dropped, &g.LastScan, &problem, &g.LastBackfill, &backfillProblem)
		g.Error.Message, g.BackfillError.Message = i18n.Decode(problem), i18n.Decode(backfillProblem)
		groups = append(groups, g)
		return err
	}, "SELECT name, enabled, backfill_days, backfill_headers, low, high, low_date, exhausted, evicted, headers, dropped, last_scan, error,"+
		" last_backfill, backfill_error FROM groups ORDER BY name")
	return groups, err
}

var groupNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+-]*(\.[A-Za-z0-9_+-]+)+$`)

func (s *Store) AddGroup(c GroupChoice) error {
	name := strings.TrimSpace(c.Name)
	if !groupNameRe.MatchString(name) {
		return i18n.E("error.group_name", "name", name)
	}
	if err := c.check(); err != nil {
		return err
	}
	res, err := s.db.exec("INSERT INTO groups (name, backfill_days, backfill_headers) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", name, c.BackfillDays, c.BackfillHeaders)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return i18n.E("error.group_exists", "name", name)
	}
	return nil
}

func (s *Store) UpdateGroup(c GroupChoice) error {
	if err := c.check(); err != nil {
		return err
	}
	return hit(s.db.exec("UPDATE groups SET enabled = ?, backfill_days = ?, backfill_headers = ? WHERE name = ?",
		c.Enabled, c.BackfillDays, c.BackfillHeaders, c.Name))
}

// GroupLimits applies to all groups at once. What is missing stays as it is.
type GroupLimits struct {
	BackfillDays    *int   `json:"backfill_days"`
	BackfillHeaders *int64 `json:"backfill_headers"`
}

func (s *Store) LimitGroups(l GroupLimits) error {
	if l.BackfillDays != nil && *l.BackfillDays < 0 || l.BackfillHeaders != nil && *l.BackfillHeaders < 0 {
		return i18n.E("error.negative_group")
	}
	_, err := s.db.exec("UPDATE groups SET backfill_days = coalesce(?::integer, backfill_days), backfill_headers = coalesce(?::bigint, backfill_headers)",
		l.BackfillDays, l.BackfillHeaders)
	return err
}

func (s *Store) DeleteGroup(name string) error {
	return hit(s.db.exec("DELETE FROM groups WHERE name = ?", name))
}

// Mark is one of the two cursors of a group. New posts and backfill keep separate
// ones, so that both can read at the same time without overwriting each other.
type Mark struct {
	Backfill  bool
	From      int64 // backfill only: where it was before
	Position  int64 // 0 = stays where it is
	Date      int64 // backfill only: date of the oldest posts, 0 = unchanged
	Exhausted bool  // backfill only: the server has nothing older
}

// ErrMoved means: the cursor of the backfill was reset in the meantime because the
// server has renumbered the group. What was read is stored all the same.
var ErrMoved = errors.New("the cursor has changed")

func setMark(tx conn, group string, mark Mark) (moved bool, err error) {
	if mark.Position <= 0 {
		return false, nil
	}
	if !mark.Backfill {
		_, err := tx.exec("UPDATE groups SET high = greatest(high, ?) WHERE name = ?", mark.Position, group)
		return false, err
	}
	res, err := tx.exec("UPDATE groups SET low = ?, low_date = coalesce(nullif(?::bigint, 0), low_date), exhausted = ? WHERE name = ? AND low = ?",
		mark.Position, mark.Date, mark.Exhausted, group, mark.From)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 0, nil
}

// SetCursor sets both cursors, only needed for new or renumbered groups.
func (s *Store) SetCursor(g Group) error {
	_, err := s.db.exec("UPDATE groups SET low = ?, high = ?, low_date = ?, exhausted = ?, evicted = FALSE WHERE name = ?",
		g.Low, g.High, g.LowDate, g.Exhausted, g.Name)
	return err
}

// Visited records when it was last a group's turn and whether something went wrong.
func (s *Store) Visited(group string, backfill bool, problem i18n.Message) error {
	query := "UPDATE groups SET last_scan = ?, error = ? WHERE name = ?"
	if backfill {
		query = "UPDATE groups SET last_backfill = ?, backfill_error = ? WHERE name = ?"
	}
	_, err := s.db.exec(query, time.Now().Unix(), problem.Encode(), group)
	return err
}
