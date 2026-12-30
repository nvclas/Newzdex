package store

import (
	"slices"
	"strconv"
	"time"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
	"newzdex/internal/parse"
)

const deleteAtOnce = 2000

// maxWaiting is how many random names may wait for the check, whatever their age.
var maxWaiting = 50_000

// Purge deletes junk that has not received anything new for a while, and everything
// beyond the retention time. What can still be completed stays. Random names and
// unwanted releases go after one day, in many groups they are the majority. But before
// that, the check gets to look for the real name.
func (s *Store) Purge() (removed int64, err error) {
	cfg, now := s.Settings(), time.Now().Unix()
	if cfg.Filter.PurgeAtOnce {
		final, args := finalClause(cfg.Filter, now)
		if removed, err = s.deleteWhere(true, final, args...); err != nil {
			return removed, err
		}
	}
	if days := int64(cfg.Filter.PurgeAfterDays); days > 0 {
		filter := cfg.Filter
		if filter.pending(now) {
			filter.Include = nil
		}
		junk, args := junkClause(filter)
		args = append(args, unreadable, now-day, now-days*day, window)
		waiting, still := cfg.Filter.waiting()
		// Releases at the edge of the backfill still receive older parts
		n, err := s.deleteWhere(true, junk+" AND r.updated < CASE WHEN r.flags & ? <> 0 OR NOT "+parseWishes(filter.Include).condition()+" THEN ?::bigint ELSE ?::bigint END AND NOT EXISTS ("+
			"SELECT 1 FROM groups g WHERE g.enabled AND NOT g.exhausted AND abs(r.posted - g.low_date) < ?"+
			" AND g.name = ANY(string_to_array(r.groups, ',')))"+waiting, append(args, still...)...)
		if removed += n; err != nil {
			return removed, err
		}
	}
	if days := int64(cfg.General.RetentionDays); days > 0 {
		n, err := s.deleteWhere(false, "r.last_posted < ?", now-days*day)
		if removed += n; err != nil {
			return removed, err
		}
	}
	_, err = s.db.exec("DELETE FROM sessions WHERE expires < ?", now)
	return removed, err
}

// waiting is the SQL condition that spares random names the check has not come to yet.
// If there are too many, that applies to the newest.
func (f Filter) waiting() (string, []any) {
	if !f.resolving() {
		return "", nil
	}
	f.Include, f.Unreadable, f.HideUnchecked = nil, false, false
	junk, args := junkClause(f)
	waits := "r.checked = 0 AND r.flags & " + strconv.Itoa(unreadable) + " <> 0 AND NOT " + junk
	return " AND NOT (" + waits + " AND r.posted > coalesce((SELECT r.posted FROM releases r WHERE " + waits + " ORDER BY r.posted DESC OFFSET ? LIMIT 1), 0))",
		append(slices.Concat(args, args), maxWaiting)
}

// finalClause is the SQL condition for everything filtered out that neither further
// parts nor the check can save. These have to wait for the usual time:
//   - random names that are still to be checked
//   - single files that a PAR2 set may name, and sets that still look for their files
//   - duplicates, in case the better upload turns out to be broken
//   - films and episodes with gaps, because some come back bit by bit (see reach)
func finalClause(f Filter, now int64) (string, []any) {
	other := f
	other.Include, other.Unreadable, other.Duplicates, other.HideUnchecked = nil, false, false, false
	junk, args := junkClause(other)
	random := "r.flags & " + strconv.Itoa(unreadable) + " <> 0"
	judged := "(r.checked > 0 OR NOT " + random + ")"
	if !f.resolving() {
		judged = "TRUE"
	}
	return "NOT r.approved AND (" + junk + " OR " + judged + " AND (NOT " + parseWishes(f.Include).condition() + " OR ? AND " + random + "))" +
			// Everything around it has been read: the latest posts and, going backwards, a day more
			" AND r.last_posted < ? AND NOT EXISTS (SELECT 1 FROM groups g WHERE g.name = ANY(string_to_array(r.groups, ','))" +
			" AND (g.enabled AND NOT g.exhausted AND g.backfill_days > 0 AND (g.low_date = 0 OR r.posted - g.low_date < ?)" +
			" OR EXISTS (SELECT 1 FROM retries x WHERE x.grp = g.name AND x.backfill)))" +
			" AND NOT (" + random + " AND r.files = 1 AND r.fingerprint <> '')" +
			" AND NOT (r.completion < 100 AND r.checked = 0 AND r.category / 1000 IN (2, 5) AND NOT " + random + " AND " + parseWishes(f.Include).condition() + ")" +
			" AND NOT EXISTS (SELECT 1 FROM wanted_files w WHERE w.release_id = r.id AND w.name <> '')",
		append(args, f.Unreadable, now-window, window)
}

// deleteWhere deletes in small portions, so that reading can go on in between.
func (s *Store) deleteWhere(record bool, where string, args ...any) (removed int64, err error) {
	args = append(args, unreadable, deleteAtOnce)
	logged := 0
	for {
		var ids []int64
		var purged []Reject
		random := 0
		if err := s.db.each(func(scan func(...any) error) error {
			r, err := s.scanRelease(scan)
			ids = append(ids, r.ID)
			// A sample of random names is enough, otherwise they crowd out everything else in the log
			if parse.NameFlags(r.Name) != 0 {
				random++
			}
			if record && random <= unreadablePerBatch && logged < keptRejects/5 {
				purged = append(purged, rejectOf(r))
				logged++
			}
			return err
		}, "SELECT "+s.releaseColumns()+" FROM releases r WHERE "+where+" ORDER BY r.flags & ? <> 0, r.posted DESC LIMIT ?", args...); err != nil || len(ids) == 0 {
			return removed, err
		}
		n, err := s.deleteReleases(ids, purged)
		if removed += n; err != nil || len(ids) < deleteAtOnce {
			return removed, err
		}
	}
}

func (s *Store) deleteReleases(ids []int64, log []Reject) (removed int64, err error) {
	err = s.index(true, func(tx conn) error {
		res, err := tx.exec("DELETE FROM releases WHERE id = ANY(?)", pq.Array(ids))
		if err != nil {
			return err
		}
		removed, _ = res.RowsAffected()
		if len(log) == 0 {
			return nil
		}
		return logRejects(tx, log)
	})
	return removed, err
}

func rejectOf(r Release) Reject {
	entry := Reject{Time: time.Now().Unix(), Group: r.Groups[0], Name: r.Name, Poster: r.Poster}
	var details []i18n.Message
	for _, reason := range r.Junk {
		entry.Reasons = append(entry.Reasons, reason.Name)
		details = append(details, reason.Detail.Message)
	}
	entry.Detail.Message = i18n.Join(details...)
	return entry
}
