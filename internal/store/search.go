package store

import (
	"strings"
	"time"

	"github.com/lib/pq"
)

type Query struct {
	Text             string
	Categories       []int
	Group            string
	MaxAgeDays       int64
	MinSize, MaxSize int64
	Sort             string // posted, size, name, completion, relevance
	Ascending        bool
	Junk             bool       // only what was filtered out
	Tags             [][]string // attributes as given by parse.Tag, one of each choice has to match
	Titles           []string   // keys of a film or series, see TitleKeys
	Named            Named      // what counts as a match besides the text
	Season, Episode  *int
	AirDate          string // "2026-12-27" or just the beginning of it
	Limit, Offset    int
}

// Named is a film or an episode under all of its names.
// An episode without a season is counted through.
type Named struct {
	Titles          []string
	Season, Episode *int
}

var sortColumns = map[string]string{"posted": "r.posted", "size": "r.size", "name": "lower(r.name)", "completion": "r.completion"}

// byRelevance weighs matches in the name, completeness, quality and age in years. A
// checked content counts as much as one year.
const byRelevance = "ts_rank('{0, 0.1, 0.2, 1}', r.search, ?::tsquery, 1) * 10 - (100 - r.completion) * 0.1 + r.quality * 0.02" +
	" + CASE WHEN r.checked > 0 THEN 0.2 ELSE 0 END - least((extract(epoch FROM now()) - r.posted) / 31536000, 10) * 0.2"

// inSeason also finds "Show.E03" in season 1, that is how databases list short series.
const inSeason = "(r.season = ? OR ? = 1 AND r.season < 0 AND r.episode >= 0)"

func ValidSort(name string) bool { return name == "relevance" || sortColumns[name] != "" }

func (s *Store) Search(q Query) (total int, list []Release, err error) {
	list = []Release{}
	where, match := []string{}, ""
	junk, args := junkClause(s.Settings().Filter)
	if q.Junk {
		where = append(where, junk)
	} else {
		where = append(where, "NOT "+junk)
	}
	if strings.TrimSpace(q.Text) != "" {
		if match = searchQuery(q.Text); match == "" {
			return 0, list, nil
		}
		condition := "r.search @@ ?::tsquery"
		args = append(args, match)
		if len(q.Named.Titles) > 0 {
			named := "r.title_key = ANY(?)"
			args = append(args, pq.Array(q.Named.Titles))
			if q.Named.Season != nil {
				named, args = named+" AND "+inSeason, append(args, *q.Named.Season, *q.Named.Season)
			} else if q.Named.Episode != nil {
				named += " AND r.season < 0"
			}
			if q.Named.Episode != nil {
				named, args = named+" AND ? BETWEEN r.episode AND r.last_episode", append(args, *q.Named.Episode)
			}
			condition = "(" + condition + " OR " + named + ")"
		}
		where = append(where, condition)
	}
	if len(q.Tags) > 0 {
		where, args = append(where, "r.search @@ ?::tsquery"), append(args, tagQuery(q.Tags))
	}
	if len(q.Categories) > 0 {
		var ranges []string
		for _, c := range q.Categories {
			last := c
			if c%1000 == 0 {
				last = c + 999
			}
			ranges, args = append(ranges, "r.category BETWEEN ? AND ?"), append(args, c, last)
		}
		where = append(where, "("+strings.Join(ranges, " OR ")+")")
	}
	if q.Group != "" {
		where, args = append(where, "? = ANY(string_to_array(r.groups, ','))"), append(args, q.Group)
	}
	if q.MaxAgeDays > 0 {
		where, args = append(where, "r.posted >= ?"), append(args, time.Now().Unix()-q.MaxAgeDays*day)
	}
	if q.MinSize > 0 {
		where, args = append(where, "r.size >= ?"), append(args, q.MinSize)
	}
	if q.MaxSize > 0 {
		where, args = append(where, "r.size <= ?"), append(args, q.MaxSize)
	}
	if len(q.Titles) > 0 {
		where, args = append(where, "r.title_key = ANY(?)"), append(args, pq.Array(q.Titles))
	}
	if q.Season != nil {
		where, args = append(where, inSeason), append(args, *q.Season, *q.Season)
	}
	if q.Episode != nil {
		where, args = append(where, "? BETWEEN r.episode AND r.last_episode"), append(args, *q.Episode)
	}
	if q.AirDate != "" {
		where, args = append(where, "starts_with(r.air_date, ?)"), append(args, q.AirDate)
	}
	clause := " FROM releases r WHERE " + strings.Join(where, " AND ")
	if err = s.db.row("SELECT count(*)"+clause, args...).Scan(&total); err != nil {
		return 0, nil, err
	}
	column, direction := sortColumns[q.Sort], " DESC"
	if column == "" {
		column = sortColumns["posted"]
	}
	if q.Ascending {
		direction = " ASC"
	}
	if q.Sort == "relevance" && match != "" { // without a search term the date decides
		column, direction, args = byRelevance, " DESC", append(args, match)
	}
	list, err = s.readReleases("SELECT "+s.releaseColumns()+clause+" ORDER BY "+column+direction+", r.id"+direction+" LIMIT ? OFFSET ?",
		append(args, q.Limit, q.Offset)...)
	return total, list, err
}
