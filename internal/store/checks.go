package store

import (
	"strconv"
	"strings"
	"time"

	"newzdex/internal/archive"
	"newzdex/internal/media"
	"newzdex/internal/parse"
)

const (
	recheckDays  = 30        // after this the availability is checked again
	checkBackoff = time.Hour // after a connection error
	maxNFO       = 64 << 10
)

// Unchecked returns releases whose content still has to be checked, newest first.
// What is filtered out anyway is not downloaded at all. The check is the chance for
// random names to get a real one, so they get a quarter of the places even if the
// others alone would fill them all.
func (s *Store) Unchecked(limit int) ([]Release, error) {
	named, err := s.unchecked("r.flags & ? = 0", limit)
	if err != nil {
		return nil, err
	}
	random, err := s.unchecked("r.flags & ? <> 0", max(limit/4, limit-len(named)))
	if err != nil {
		return nil, err
	}
	list := make([]Release, 0, limit)
	named = named[:min(len(named), limit-len(random))]
	for len(named)+len(random) > 0 { // mixed, a run can be interrupted at any time
		n, m := min(3, len(named)), min(1, len(random))
		list = append(append(list, named[:n]...), random[:m]...)
		named, random = named[n:], random[m:]
	}
	return list, nil
}

func (s *Store) unchecked(names string, limit int) ([]Release, error) {
	filter, hopeless := s.Settings().Filter, "FALSE"
	filter.HideUnchecked = false
	if filter.resolving() { // whether a random name matches the terms is only known afterwards
		filter.Unreadable, filter.Include = false, nil
		hopeless = "r.flags & " + strconv.Itoa(unreadable) + " = 0 AND NOT " + s.Settings().wishes.condition()
	}
	junk, args := junkClause(filter)
	now := time.Now().Unix()
	args = append(append([]any{now - recheckDays*day, now}, args...), unreadable, limit)
	return s.readReleases("SELECT "+s.releaseColumns()+" FROM releases r WHERE r.checked < ? AND r.check_after <= ? AND NOT "+junk+" AND NOT ("+hopeless+") AND "+names+
		" ORDER BY r.checked > 0, r.posted DESC LIMIT ?", args...)
}

// CheckResult is what a check of the content has found out.
type CheckResult struct {
	Findings    int
	Notes       []parse.Note
	Contents    []string // files in the archive
	Media       *media.Info
	NFO         string
	Resolved    parse.Candidate     // real name, only looked for with random names
	Fingerprint string              // identifies the content
	Protected   []archive.Protected // files according to PAR2
	Suffix      string              // matching extension, in case the random name is itself a PAR2 file
}

// SaveCheck stores the result and rates the release again. checkFlags are the bits
// that only the content check decides on; block list and duplicates stay untouched.
func (s *Store) SaveCheck(release int64, result CheckResult, checkFlags int) error {
	probe := ""
	if result.Media != nil {
		probe = encode(result.Media)
	}
	expected := 0
	for _, file := range result.Protected {
		if !parse.IsSidecar(file.Name) { // an NFO easily goes missing, that does not matter
			expected++
		}
	}
	return s.lookups(func(tx conn) error {
		merged := false
		res, err := tx.exec("UPDATE releases SET findings = (findings & ~?::int) | ?, check_notes = ?, contents = ?, media = ?, expected = ?,"+
			" resolved = coalesce(nullif(?, ''), resolved), resolved_from = coalesce(nullif(?, ''), resolved_from), fingerprint = ?, checked = ? WHERE id = ?",
			checkFlags, result.Findings, encode(result.Notes), strings.Join(result.Contents, "\n"), probe, expected,
			result.Resolved.Name, result.Resolved.Source,
			result.Fingerprint, time.Now().Unix(), release)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil // deleted in the meantime
		}
		if result.NFO != "" {
			text := strings.ToValidUTF8(result.NFO[:min(len(result.NFO), maxNFO)], "")
			if _, err := tx.exec("INSERT INTO nfos VALUES (?, ?) ON CONFLICT (release_id) DO UPDATE SET text = excluded.text", release, text); err != nil {
				return err
			}
		}
		if release, merged, err = mergeHidden(tx, release, result); err != nil {
			return err
		}
		if merged {
			s.files.clear() // files have moved to another release
		}
		return refresh(tx, []int64{release})
	})
}

func (s *Store) PostponeCheck(release int64) error {
	_, err := s.db.exec("UPDATE releases SET check_after = ? WHERE id = ?", time.Now().Add(checkBackoff).Unix(), release)
	return err
}

// RequestCheck has a release checked again in the next run.
func (s *Store) RequestCheck(guid string) error {
	return hit(s.db.exec("UPDATE releases SET checked = 0, check_after = 0, findings = 0, check_notes = '' WHERE guid = ?", guid))
}

func (s *Store) NFO(release int64) (text string, err error) {
	err = s.db.row("SELECT coalesce((SELECT text FROM nfos WHERE release_id = ?), '')", release).Scan(&text)
	return text, err
}

// Alternatives returns other uploads with the same name or the same content.
func (s *Store) Alternatives(r Release) ([]Release, error) {
	return s.readReleases("SELECT "+s.releaseColumns()+" FROM releases r, (SELECT id, norm, fingerprint FROM releases WHERE id = ?) me"+
		" WHERE r.id <> me.id AND (r.norm = me.norm OR me.fingerprint <> '' AND r.fingerprint = me.fingerprint)"+
		" ORDER BY r.completion DESC, r.posted DESC LIMIT 10", r.ID)
}
