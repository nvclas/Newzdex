package store

import (
	"database/sql"
	"errors"

	"newzdex/internal/parse"
)

// In some uploads every file has a random name of its own and nothing connects them.
// While reading, every file then becomes a release of its own. Only PAR2 reveals
// what belongs together: it names checksum and real name of every file. mergeHidden
// joins such pieces and returns the release that the checked one has become part of.
func mergeHidden(tx conn, release int64, result CheckResult) (target int64, merged bool, err error) {
	if len(result.Protected) == 0 {
		return adopt(tx, release, result.Fingerprint)
	}
	var files int
	if err := tx.row("SELECT count(*) FROM files WHERE release_id = ?", release).Scan(&files); err != nil || files >= len(result.Protected) {
		return release, false, err
	}
	if result.Suffix != "" { // a PAR2 file should count as one, too
		if _, err := tx.exec("UPDATE files SET filename = filename || ? WHERE release_id = ?", result.Suffix, release); err != nil {
			return 0, false, err
		}
	}
	for _, file := range result.Protected { // perhaps part of the same set is there already
		var other int64
		err := tx.row("SELECT o.id FROM wanted_files w JOIN releases o ON o.id = w.release_id JOIN releases me ON me.id = ?"+
			" WHERE w.fingerprint = ? AND o.id <> me.id AND abs(o.posted - me.posted) <= ? LIMIT 1", release, file.Fingerprint, window).Scan(&other)
		if err == nil {
			return other, true, move(tx, release, other, "")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, false, err
		}
	}
	for _, file := range result.Protected {
		if _, err := tx.exec("INSERT INTO wanted_files VALUES (?, ?, ?) ON CONFLICT DO NOTHING", file.Fingerprint, release, file.Name); err != nil {
			return 0, false, err
		}
		var part int64
		err := tx.row("SELECT r.id FROM releases r, releases me WHERE me.id = ? AND r.fingerprint = ? AND r.id <> me.id AND r.flags & ? <> 0"+
			" AND r.files = 1 ORDER BY abs(r.posted - me.posted) LIMIT 1", release, file.Fingerprint, unreadable).Scan(&part)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return 0, false, err
		}
		if _, moved, err := adopt(tx, part, file.Fingerprint); err != nil {
			return 0, false, err
		} else if moved {
			merged = true
		}
	}
	return release, merged, nil
}

// adopt assigns a single file to the release whose PAR2 set names it.
func adopt(tx conn, release int64, fingerprint string) (target int64, merged bool, err error) {
	var name string
	err = tx.row("SELECT w.release_id, w.name FROM wanted_files w JOIN releases r ON r.id = ? AND r.files = 1 AND r.flags & ? <> 0"+
		" WHERE w.fingerprint = ? AND w.release_id <> r.id AND w.name <> '' LIMIT 1", release, unreadable, fingerprint).Scan(&target, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return release, false, nil
	} else if err != nil {
		return 0, false, err
	}
	if _, err := tx.exec("UPDATE wanted_files SET name = '' WHERE fingerprint = ? AND release_id = ?", fingerprint, target); err != nil {
		return 0, false, err
	}
	return target, true, move(tx, release, target, name)
}

// move transfers all files and deletes the empty release. The target is checked once
// more as soon as it is complete.
func move(tx conn, from, to int64, name string) error {
	if name != "" {
		base, volume := parse.SplitName(name)
		if _, err := tx.exec("UPDATE files SET filename = ?, base = ?, volume = ? WHERE release_id = ?", name, base, volume, from); err != nil {
			return err
		}
	}
	for _, query := range []string{
		"UPDATE files SET release_id = ?2 WHERE release_id = ?1",
		"INSERT INTO release_days SELECT key, day, ?2::bigint FROM release_days WHERE release_id = ?1 ON CONFLICT DO NOTHING",
		"UPDATE releases r SET posted = least(r.posted, o.posted), last_posted = greatest(r.last_posted, o.last_posted)," +
			" updated = greatest(r.updated, o.updated), checked = 0, check_after = 0 FROM releases o WHERE o.id = ?1 AND r.id = ?2",
	} {
		if _, err := tx.exec(query, from, to); err != nil {
			return err
		}
	}
	_, err := tx.exec("DELETE FROM releases WHERE id = ?", from)
	return err
}
