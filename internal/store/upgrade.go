package store

import (
	"context"
	"log"
	"strconv"
)

// rules is the version of the rules in refresh.go and parse. Whoever changes
// something there that should apply to what is stored already increases it.
const rules = 12

const saveRules = "INSERT INTO settings VALUES ('rules', ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value"

// startWithCurrentRules keeps a new database from being considered outdated.
func (s *Store) startWithCurrentRules() error {
	_, err := s.db.exec("INSERT INTO settings SELECT 'rules', ? WHERE NOT EXISTS (SELECT 1 FROM releases) ON CONFLICT DO NOTHING", strconv.Itoa(rules))
	return err
}

// Recalculate applies changed rules to the whole index. This happens once after an
// update and may be interrupted.
func (s *Store) Recalculate(ctx context.Context, progress func(done, total int64)) error {
	var version string
	var total int64
	if err := s.db.row("SELECT coalesce((SELECT value FROM settings WHERE name = 'rules'), ''), (SELECT count(*) FROM releases)").
		Scan(&version, &total); err != nil || version == strconv.Itoa(rules) {
		return err
	}
	s.shrinking.Lock() // what is being rewritten takes up space twice, nothing has to go because of that
	defer s.shrinking.Unlock()
	log.Printf("New rules: rating %d releases again", total)
	if err := s.correctStored(); err != nil {
		return err
	}
	if err := s.readAgainTurned(ctx); err != nil {
		return err
	}
	if err := s.readAgainAdverts(ctx); err != nil {
		return err
	}
	if err := s.readAgainScattered(ctx); err != nil {
		return err
	}
	if err := s.repack(ctx); err != nil {
		return err
	}
	last, done := int64(0), int64(0)
	for ctx.Err() == nil {
		progress(done, total)
		ids, err := s.db.ids("SELECT id FROM releases WHERE id > ? ORDER BY id LIMIT 500", last)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			_, err := s.db.exec(saveRules, strconv.Itoa(rules))
			return err
		}
		if err := s.lookups(func(tx conn) error { return refresh(tx, ids) }); err != nil {
			return err
		}
		last, done = ids[len(ids)-1], done+int64(len(ids))
	}
	return ctx.Err()
}

// correctStored puts right what earlier versions stored: the runtime of a sample as
// that of the film, and titles that were not found, which are due again. It treats the
// JSON as text, because PostgreSQL refuses to read some characters in it.
func (s *Store) correctStored() error {
	if _, err := s.db.exec("UPDATE releases SET media = regexp_replace(media, '\"seconds\":[0-9]+', '\"seconds\":0')" +
		" WHERE contents ~* '(^|[^a-z])sample([^a-z]|$)' AND substring(media from '\"seconds\":([0-9]+)')::int BETWEEN 1 AND 300"); err != nil {
		return err
	}
	_, err := s.db.exec("UPDATE title_keys SET fetched = 0 WHERE title_id IS NULL")
	return err
}
