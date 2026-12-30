package store

import (
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
	"newzdex/internal/parse"
)

// Optionally the index only takes in what matches certain terms. What the subject
// rules out already is not stored at all. For random names the real name decides as
// soon as it is found.

// wishes are the lines of the list. One has to match, and in it all words.
type wishes [][]term

func parseWishes(lines []string) (list wishes) {
	for _, line := range lines {
		if terms, found := parseTerms(line); found {
			list = append(list, terms)
		}
	}
	return list
}

// condition is the SQL condition for releases that match the terms. It does without
// placeholders, because it is used in many places in queries.
func (w wishes) condition() string {
	if len(w) == 0 {
		return "TRUE"
	}
	lines := make([]string, len(w))
	for i, terms := range w {
		lines[i] = "(" + tsquery(terms, false) + ")"
	}
	return "r.search @@ " + pq.QuoteLiteral(strings.Join(lines, " | ")) + "::tsquery"
}

// match checks the same for a file that is not stored yet.
func (w wishes) match(f *parse.File) bool {
	described := parse.Describe(parse.ChooseName(f.Prefix, f.Base)).Complete(nil, parse.NFO{}, f.Prefix, f.Base).SearchWords()
	words := searchWords(strings.Join(append(described, f.Prefix, f.Base, parse.Extension(f.Name)), " . "))
	text := " " + strings.Join(words, " ") + " "
	return slices.ContainsFunc(w, func(terms []term) bool {
		return !slices.ContainsFunc(terms, func(t term) bool { return !t.in(text) })
	})
}

func (t term) in(text string) bool {
	has := func(words string) bool { return strings.Contains(text, " "+words+" ") }
	found := false
	if t.exclude {
		found = has(strings.Join(t.tokens, " "))
	} else {
		found = !slices.ContainsFunc(t.tokens, func(token string) bool { return !has(token) })
	}
	return (found || slices.ContainsFunc(t.same, has)) != t.exclude
}

// verdict says whether a file matches the terms.
type verdict int

const (
	wanted   verdict = iota
	unsure           // the name reveals nothing yet
	unwanted         // only together with something that matches
)

func (w wishes) judge(f *parse.File) verdict {
	switch {
	case len(w) == 0 || w.match(f):
		return wanted
	case parse.Informative(parse.ChooseName(f.Prefix, f.Base)):
		return unwanted
	}
	return unsure
}

// pending tells whether, after a change of the terms, the grace period is still
// running in which it can be undone without losing anything.
func (f Filter) pending(now int64) bool {
	return now-f.IncludeChanged < int64(f.PurgeAfterDays)*day
}

// checkInclude checks new terms. widened means that something can match now that was
// dropped before.
func (s *Store) checkInclude(f *Filter) (widened bool, err error) {
	f.Include = trimList(f.Include)
	for _, line := range f.Include {
		if _, found := parseTerms(line); !found {
			return false, i18n.E("error.include_line", "line", line)
		}
	}
	before := s.Settings().Filter
	if f.IncludeChanged = before.IncludeChanged; slices.Equal(f.Include, before.Include) {
		return false, nil
	}
	f.IncludeChanged = time.Now().Unix()
	added := slices.ContainsFunc(f.Include, func(line string) bool { return !covered(line, before.Include) })
	return len(before.Include) > 0 && (added || len(f.Include) == 0), nil
}

// covered tells whether everything that matches a line also matched one of the lines
// before, because it only asks for more: "german 1080p" instead of "german".
func covered(line string, before []string) bool {
	words := strings.Fields(strings.ToLower(line))
	return slices.ContainsFunc(before, func(old string) bool {
		return !slices.ContainsFunc(strings.Fields(strings.ToLower(old)), func(word string) bool { return !slices.Contains(words, word) })
	})
}

// readAgain has the backfill start over. It recognizes what is stored already.
const readAgain = "UPDATE groups SET low = high + 1, low_date = 0, exhausted = FALSE, evicted = FALSE WHERE high > 0"

// Preview predicts how much of the visible index some terms leave over.
type Preview struct {
	Matching int64 `json:"matching"`
	Total    int64 `json:"total"`
}

func (s *Store) PreviewInclude(lines []string) (p Preview, err error) {
	filter := s.Settings().Filter
	filter.Include = nil
	junk, args := junkClause(filter)
	err = s.db.row("SELECT count(*) FILTER (WHERE r.approved OR "+parseWishes(lines).condition()+"), count(*) FROM releases r WHERE NOT "+junk, args...).
		Scan(&p.Matching, &p.Total)
	return p, err
}
