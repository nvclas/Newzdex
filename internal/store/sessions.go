package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const sessionDays = 60

func newToken(prefix string) string {
	raw := make([]byte, 24)
	rand.Read(raw)
	return prefix + fmt.Sprintf("%x", raw)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Origin says which session at the OIDC provider a sign-in comes from. For a sign-in
// with a password everything is empty.
type Origin struct {
	Issuer  string
	SID     string // not every provider sends it
	IDToken string // only stored if signing out at the provider is switched on
}

func (s *Store) CreateSession(user int64, origin Origin) (token string, maxAge int, err error) {
	token, maxAge = newToken(""), sessionDays*day
	now := time.Now().Unix()
	err = s.tx(func(tx conn) error {
		if _, err := tx.exec("INSERT INTO sessions (token, user_id, expires, issuer, sid, id_token) VALUES (?, ?, ?, ?, ?, ?)",
			tokenHash(token), user, now+int64(maxAge), origin.Issuer, origin.SID, origin.IDToken); err != nil {
			return err
		}
		_, err := tx.exec("UPDATE users SET last_login = ? WHERE id = ?", now, user)
		return err
	})
	return token, maxAge, err
}

func (s *Store) SessionUser(token string) (User, error) {
	return scanUser(s.db.row("SELECT "+userColumns+" FROM sessions x JOIN users u ON u.id = x.user_id"+
		" WHERE x.token = ? AND x.expires > ? AND NOT u.disabled", tokenHash(token), time.Now().Unix()).Scan)
}

// SessionOrigin returns the origin of a session.
func (s *Store) SessionOrigin(token string) (Origin, error) {
	return readOrigin(s.db.row("SELECT issuer, sid, id_token FROM sessions WHERE token = ?", tokenHash(token)))
}

// EndSession ends a session and returns its origin. If it no longer exists, that is
// not an error.
func (s *Store) EndSession(token string) (Origin, error) {
	return readOrigin(s.db.row("DELETE FROM sessions WHERE token = ? RETURNING issuer, sid, id_token", tokenHash(token)))
}

func readOrigin(row *sql.Row) (origin Origin, err error) {
	if err = row.Scan(&origin.Issuer, &origin.SID, &origin.IDToken); errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return origin, err
}

// EndOIDCSessions ends what the provider signs out: with sid this one session,
// otherwise all sessions of the account. If it sent no sid at sign-in, the session
// cannot be matched and ends as well, to be on the safe side.
func (s *Store) EndOIDCSessions(issuer, subject, sid string) (ended int64, err error) {
	res, err := s.db.exec("DELETE FROM sessions x USING users u WHERE u.id = x.user_id AND CASE WHEN ?1 <> ''"+
		" THEN x.issuer = ?2 AND (x.sid = ?1 OR x.sid = '' AND u.oidc_issuer = ?2 AND u.oidc_subject = ?3)"+
		" ELSE ?3 <> '' AND u.oidc_issuer = ?2 AND u.oidc_subject = ?3 END", sid, issuer, subject)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
