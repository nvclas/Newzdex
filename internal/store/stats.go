package store

import "newzdex/internal/parse"

type Stats struct {
	Releases  int64            `json:"releases"`
	Size      int64            `json:"size"`
	Junk      int64            `json:"junk"`
	Reasons   map[string]int64 `json:"junk_reasons"` // a release can have several reasons
	Overruled map[string]int64 `json:"overruled"`    // approved by hand, per rule that was wrong
	Unchecked int64            `json:"unchecked"`
	Retries   int64            `json:"retries"`
	Titles    int64            `json:"titles"`   // matched films and series
	Resolved  int64            `json:"resolved"` // random names whose real name was found
	Headers   int64            `json:"headers"`
	Dropped   int64            `json:"dropped"`
	Database  int64            `json:"database_bytes"`
	Limit     int64            `json:"limit_bytes"` // maximum size, 0 = unlimited
}

func (s *Store) Stats() (st Stats, err error) {
	filter := s.Settings().Filter
	junk, args := junkClause(filter)
	st.Reasons, st.Overruled = map[string]int64{}, map[string]int64{}
	err = s.db.each(func(scan func(...any) error) error {
		var isJunk, incomplete, small, unchecked, approved, wanted bool
		var flags int
		var count, size int64
		if err := scan(&isJunk, &flags, &incomplete, &small, &unchecked, &approved, &wanted, &count, &size); err != nil {
			return err
		}
		if incomplete {
			flags &^= parse.Irreparable // would say the same thing again
		}
		names := flagNamesFor(flags)
		if incomplete {
			names = append(names, "incomplete")
		}
		if !wanted && flags&unreadable == 0 {
			names = append(names, "unwanted")
		}
		if small {
			names = append(names, "too_small")
		}
		if approved {
			for _, name := range names {
				st.Overruled[name] += count
			}
		}
		if !isJunk {
			st.Releases, st.Size = st.Releases+count, st.Size+size
			if unchecked && filter.CheckContents {
				st.Unchecked += count
			}
			return nil
		}
		st.Junk += count
		if len(names) == 0 { // hidden only because of the pending check
			names = append(names, "unchecked")
			st.Unchecked += count
		}
		for _, name := range names {
			st.Reasons[name] += count
		}
		return nil
	}, "SELECT "+junk+", (r.flags | r.findings) & ?, r.completion < ?, r.size < ?, r.checked = 0, r.approved, "+s.Settings().wishes.condition()+", count(*), sum(r.size)::bigint"+
		" FROM releases r GROUP BY 1, 2, 3, 4, 5, 6, 7", append(args, hiddenFlags(filter), filter.MinCompletion, int64(filter.MinSizeMB*1e6))...)
	if err != nil {
		return st, err
	}
	if err = s.db.row("SELECT coalesce(sum(headers), 0)::bigint, coalesce(sum(dropped), 0)::bigint, (SELECT count(*) FROM retries),"+
		" (SELECT count(*) FROM titles), (SELECT count(*) FROM releases WHERE resolved <> '') FROM groups").
		Scan(&st.Headers, &st.Dropped, &st.Retries, &st.Titles, &st.Resolved); err != nil {
		return st, err
	}
	st.Limit = s.limit()
	st.Database, err = s.databaseSize()
	return st, err
}
