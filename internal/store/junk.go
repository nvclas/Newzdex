package store

import (
	"strings"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/parse"
)

// flagNames connects the junk reasons with their names in the API.
var flagNames = []struct {
	flag int
	name string
}{
	{parse.Obfuscated, "obfuscated"}, {parse.Garbled, "garbled"}, {parse.NoPayload, "no_payload"},
	{parse.Suspicious, "suspicious"}, {parse.Implausible, "implausible"}, {parse.Password, "password"},
	{parse.Damaged, "damaged"}, {parse.Unavailable, "unavailable"}, {parse.Duplicate, "duplicate"},
	{parse.Blocked, "blocked"}, {parse.Irreparable, "irreparable"}, {parse.Bait, "bait"}, {parse.Mislabeled, "mislabeled"},
}

const unreadable = parse.Obfuscated | parse.Garbled

// hiddenFlags translates the active filters into a bit mask.
func hiddenFlags(f Filter) int {
	mask := parse.Blocked
	for _, rule := range []struct {
		active bool
		flags  int
	}{
		{f.Unreadable, unreadable}, {f.NoPayload, parse.NoPayload}, {f.Suspicious, parse.Suspicious | parse.Bait},
		{f.Implausible, parse.Implausible | parse.Mislabeled}, {f.Password, parse.Password},
		{f.Broken, parse.Damaged | parse.Unavailable}, {f.Irreparable, parse.Irreparable}, {f.Duplicates, parse.Duplicate},
	} {
		if rule.active {
			mask |= rule.flags
		}
	}
	return mask
}

// junkClause is the SQL condition for everything filtered out. It applies at the
// time of the query, so changed filters work at once.
func junkClause(f Filter) (string, []any) {
	return "(NOT r.approved AND (r.completion < ? OR r.size < ? OR (r.flags | r.findings) & ? <> 0 OR (? AND r.checked = 0)" +
			" OR NOT " + parseWishes(f.Include).condition() + "))",
		[]any{f.MinCompletion, int64(f.MinSizeMB * 1e6), hiddenFlags(f), f.CheckContents && f.HideUnchecked}
}

// Reason says why something is filtered out and what gave it away.
type Reason struct {
	Name   string    `json:"reason"`
	Detail i18n.Text `json:"detail"`
}

func because(name string, detail i18n.Message) Reason {
	return Reason{name, i18n.Text{Message: detail}}
}

// reasons applies to approved releases as well: there it shows which rules were
// wrong.
func reasons(f Filter, r Release, flags int, notes []parse.Note) (list []Reason) {
	if r.Completion < f.MinCompletion {
		flags &^= parse.Irreparable // would say the same thing again
		list = append(list, because("incomplete", i18n.T("why.incomplete", "share", r.Completion, "wanted", f.MinCompletion)))
	}
	if !r.wanted && flags&unreadable == 0 { // a random name says nothing about this yet
		list = append(list, because("unwanted", i18n.T("why.unwanted", "terms", strings.Join(f.Include, ", "))))
	}
	if r.Size < int64(f.MinSizeMB*1e6) {
		list = append(list, because("too_small", i18n.T("why.too_small", "size", float64(r.Size)/1e6, "wanted", f.MinSizeMB)))
	}
	flags &= hiddenFlags(f)
	for _, known := range flagNames {
		if flags&known.flag == 0 {
			continue
		}
		reason := Reason{Name: known.name}
		for _, note := range notes {
			if note.Flag == known.flag {
				reason.Detail.Message = note.Message
			}
		}
		if known.flag == parse.Blocked {
			reason.Detail.Message = i18n.Raw(blockedBy(f.BlockedPosters, r.Poster))
		}
		list = append(list, reason)
	}
	if f.CheckContents && f.HideUnchecked && r.Checked == 0 {
		list = append(list, Reason{Name: "unchecked"})
	}
	return list
}

func flagNamesFor(flags int) (names []string) {
	for _, f := range flagNames {
		if flags&f.flag != 0 {
			names = append(names, f.name)
		}
	}
	return names
}

// Approve exempts a release from all filters or subjects it to them again.
func (s *Store) Approve(guid string, approved bool) error {
	return hit(s.db.exec("UPDATE releases SET approved = ? WHERE guid = ?", approved, guid))
}

func (s *Store) markBlocked(posters []string) error {
	return s.index(true, func(tx conn) error { // the cache still knows what was dropped by the old rules
		if _, err := tx.exec("UPDATE releases SET findings = findings & ~?1::int WHERE findings & ?1::int <> 0", parse.Blocked); err != nil {
			return err
		}
		for _, poster := range posters {
			if _, err := tx.exec("UPDATE releases SET findings = findings | ? WHERE strpos(lower(poster), lower(?)) > 0", parse.Blocked, poster); err != nil {
				return err
			}
		}
		return nil
	})
}

// blockedBy returns the entry of the block list that matches a poster.
func blockedBy(posters []string, poster string) string {
	if len(posters) == 0 {
		return ""
	}
	poster = strings.ToLower(poster)
	for _, part := range posters {
		if strings.Contains(poster, strings.ToLower(part)) {
			return part
		}
	}
	return ""
}

// MarkDuplicates marks uploads that exist already: with the same content, whatever
// their name, or with the same name and almost the same size. For incomplete ones
// the projected size counts. The most complete one stays visible, in a tie the older
// one.
func (s *Store) MarkDuplicates() error {
	filter := s.Settings().Filter
	filter.Duplicates = false // otherwise duplicates would rule each other out
	junk, args := junkClause(filter)
	projected := "r.size / nullif(r.completion, 0)"
	better := "(o.completion, -o.posted, -o.id) > (r.completion, -r.posted, -r.id)"
	recent := time.Now().Unix() - 3*day
	return s.index(false, func(tx conn) error {
		// Old groups have thousands of leftovers with the same name. So first comes what
		// others can be a duplicate of, everything else is only compared with that.
		_, err := tx.exec("WITH good AS MATERIALIZED (SELECT r.id, r.norm, r.fingerprint, r.completion, r.posted, "+projected+" AS size FROM releases r WHERE NOT "+junk+"),"+
			" candidate AS MATERIALIZED (SELECT r.id, r.norm, r.fingerprint, r.completion, r.posted, "+projected+" AS size, r.findings & ? <> 0 AS before"+
			" FROM releases r WHERE (r.updated > ? OR r.checked > ? OR r.findings & ? <> 0) AND (r.flags & ? = 0 OR r.fingerprint <> '')),"+
			" double AS (SELECT r.id FROM candidate r JOIN good o ON o.fingerprint = r.fingerprint WHERE r.fingerprint <> '' AND "+better+
			" UNION SELECT r.id FROM candidate r JOIN good o ON o.norm = r.norm WHERE abs(o.posted - r.posted) < ? AND abs(o.size - r.size) <= r.size / 50 AND "+better+")"+
			" UPDATE releases r SET findings = r.findings # ? FROM candidate c LEFT JOIN double d ON d.id = c.id WHERE c.id = r.id AND c.before <> (d.id IS NOT NULL)",
			append(args, parse.Duplicate, recent, recent, parse.Duplicate, unreadable, 30*day, parse.Duplicate)...)
		return err
	})
}
