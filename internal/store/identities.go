package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"newzdex/internal/i18n"
)

// Identity is an account at the OIDC provider.
type Identity struct {
	Issuer, Subject, Name, Email string
	Username                     string // as given by the provider, unlike Name never pieced together
	EmailVerified                bool
	Role                         string // empty = the provider does not control the role
}

// OIDCUser finds the linked account or creates it, if that is allowed. It never matches
// accounts by name or email, see AdoptOIDC for that.
func (s *Store) OIDCUser(id Identity, create bool) (User, error) {
	u, err := scanUser(s.db.row("SELECT "+userColumns+" FROM users u WHERE u.oidc_issuer = ? AND u.oidc_subject = ?",
		id.Issuer, id.Subject).Scan)
	if err == nil {
		if id.Role != "" && id.Role != u.Role && !u.Disabled {
			// The last administrator account keeps its role
			if err := s.UpdateUser(u.ID, id.Role, false); err == nil {
				u.Role = id.Role
			}
		}
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) || !create {
		return u, err
	}
	name, err := validName(id.Name)
	if err != nil {
		name = "user"
	}
	for i := 1; ; i++ {
		candidate := name
		if i > 1 {
			candidate = fmt.Sprintf("%s-%d", name, i)
		}
		u, err = s.CreateUser(NewUser{Name: candidate, Email: id.Email, Role: id.Role, issuer: id.Issuer, subject: id.Subject}, false)
		var taken *i18n.Error
		if !errors.As(err, &taken) || i == 50 {
			return u, err
		}
	}
}

// AdoptOIDC links someone who signs in for the first time with an account that has the
// same verified email address or, failing that, the same user name. This is only for
// providers whose users cannot choose both as they like, otherwise anyone could take
// over any account. Accounts that are linked or blocked are left alone.
func (s *Store) AdoptOIDC(id Identity) error {
	return s.accounts(func(tx conn) error {
		var known bool
		if err := tx.row("SELECT EXISTS (SELECT 1 FROM users WHERE oidc_issuer = ? AND oidc_subject = ?)", id.Issuer, id.Subject).Scan(&known); err != nil || known {
			return err
		}
		email := ""
		if id.EmailVerified {
			email = strings.TrimSpace(id.Email)
		}
		// Two accounts with the same address are not a match for either
		_, err := tx.exec("WITH free AS (SELECT id, lower(name) = lower(?1) AS named, email <> '' AND lower(email) = lower(?2) AS mailed"+
			" FROM users WHERE oidc_subject = '' AND NOT disabled)"+
			" UPDATE users SET oidc_issuer = ?3, oidc_subject = ?4 WHERE id = coalesce("+
			"(SELECT min(id) FROM free WHERE mailed HAVING count(*) = 1), (SELECT id FROM free WHERE named))",
			strings.TrimSpace(id.Username), email, id.Issuer, id.Subject)
		return err
	})
}

// Namesake tells whether someone who signs in for the first time has the name of an
// account that is not linked yet. It may be the same person, but only the password of
// that account can prove it.
func (s *Store) Namesake(id Identity) (found bool, err error) {
	err = s.db.row("SELECT EXISTS (SELECT 1 FROM users WHERE lower(name) = lower(?) AND oidc_subject = '')"+
		" AND NOT EXISTS (SELECT 1 FROM users WHERE oidc_issuer = ? AND oidc_subject = ?)",
		strings.TrimSpace(id.Name), id.Issuer, id.Subject).Scan(&found)
	return found, err
}

// LinkOIDC links an account that is signed in with an identity at the provider. If the
// identity already created an account of its own that has no password, the two are
// merged: whoever gets here has proven to own both.
func (s *Store) LinkOIDC(user int64, id Identity) error {
	return s.accounts(func(tx conn) error {
		var other int64
		var separate bool
		err := tx.row("SELECT id, password <> '' OR disabled FROM users WHERE oidc_issuer = ? AND oidc_subject = ? AND id <> ?",
			id.Issuer, id.Subject, user).Scan(&other, &separate)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case separate:
			return i18n.E("error.identity_taken")
		default:
			if _, err := tx.exec("UPDATE api_keys SET user_id = ? WHERE user_id = ?", user, other); err != nil {
				return err
			}
			if _, err := tx.exec("DELETE FROM users WHERE id = ?", other); err != nil {
				return err
			}
		}
		if err := hit(tx.exec("UPDATE users SET oidc_issuer = ?, oidc_subject = ? WHERE id = ?", id.Issuer, id.Subject, user)); err != nil {
			return err
		}
		return keepAdmin(tx)
	})
}

func (s *Store) UnlinkOIDC(user int64) error {
	u, err := s.User(user)
	if err != nil {
		return err
	}
	if !u.HasPassword {
		return i18n.E("error.password_first")
	}
	_, err = s.db.exec("UPDATE users SET oidc_issuer = '', oidc_subject = '' WHERE id = ?", user)
	return err
}
