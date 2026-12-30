package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"newzdex/internal/i18n"
)

type User struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	HasPassword bool   `json:"has_password"`
	HasOIDC     bool   `json:"has_oidc"`
	Created     int64  `json:"created"`
	LastLogin   int64  `json:"last_login"`
	password    string
}

func (u User) Admin() bool { return u.Role == "admin" }

const userColumns = "u.id, u.name, u.email, u.role, u.disabled, u.password, u.oidc_subject <> '', u.created, u.last_login"

func scanUser(scan func(...any) error, extra ...any) (u User, err error) {
	err = scan(append([]any{&u.ID, &u.Name, &u.Email, &u.Role, &u.Disabled, &u.password, &u.HasOIDC, &u.Created, &u.LastLogin}, extra...)...)
	u.HasPassword = u.password != ""
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return u, err
}

func (s *Store) Users() ([]User, error) {
	users := []User{}
	err := s.db.each(func(scan func(...any) error) error {
		u, err := scanUser(scan)
		users = append(users, u)
		return err
	}, "SELECT "+userColumns+" FROM users u ORDER BY lower(u.name)")
	return users, err
}

func (s *Store) User(id int64) (User, error) {
	return scanUser(s.db.row("SELECT "+userColumns+" FROM users u WHERE u.id = ?", id).Scan)
}

// NeedsSetup is true as long as there is no account.
func (s *Store) NeedsSetup() (bool, error) {
	var n int
	err := s.db.row("SELECT count(*) FROM (SELECT 1 FROM users LIMIT 1) u").Scan(&n)
	return n == 0, err
}

type NewUser struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
	issuer   string
	subject  string
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 64 || strings.ContainsAny(name, "\r\n\t") {
		return "", i18n.E("error.username")
	}
	return name, nil
}

// CreateUser creates an account. first requires it to be the very first one; that
// account always becomes administrator.
func (s *Store) CreateUser(n NewUser, first bool) (User, error) {
	name, err := validName(n.Name)
	if err != nil {
		return User{}, err
	}
	hash := ""
	if n.subject == "" || n.Password != "" {
		if hash, err = hashPassword(n.Password); err != nil {
			return User{}, err
		}
	}
	if n.Role != "admin" {
		n.Role = "user"
	}
	var id int64
	err = s.accounts(func(tx conn) error {
		if first {
			var count int
			if err := tx.row("SELECT count(*) FROM users").Scan(&count); err != nil {
				return err
			}
			if count > 0 {
				return i18n.E("error.setup_done")
			}
			n.Role = "admin"
		}
		var taken int
		if err := tx.row("SELECT count(*) FROM users WHERE lower(name) = lower(?)", name).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return i18n.E("error.username_taken")
		}
		return tx.row("INSERT INTO users (name, email, password, role, oidc_issuer, oidc_subject, created) VALUES (?,?,?,?,?,?,?) RETURNING id",
			name, strings.TrimSpace(n.Email), hash, n.Role, n.issuer, n.subject, time.Now().Unix()).Scan(&id)
	})
	if err != nil {
		return User{}, err
	}
	return s.User(id)
}

// keepAdmin prevents all administrators from locking themselves out.
func keepAdmin(tx conn) error {
	var admins int
	if err := tx.row("SELECT count(*) FROM users WHERE role = 'admin' AND NOT disabled").Scan(&admins); err != nil {
		return err
	}
	if admins == 0 {
		return i18n.E("error.last_admin")
	}
	return nil
}

func (s *Store) UpdateUser(id int64, role string, disabled bool) error {
	if role != "admin" {
		role = "user"
	}
	return s.accounts(func(tx conn) error {
		if err := hit(tx.exec("UPDATE users SET role = ?, disabled = ? WHERE id = ?", role, disabled, id)); err != nil {
			return err
		}
		if disabled {
			if _, err := tx.exec("DELETE FROM sessions WHERE user_id = ?", id); err != nil {
				return err
			}
		}
		return keepAdmin(tx)
	})
}

func (s *Store) DeleteUser(id int64) error {
	return s.accounts(func(tx conn) error {
		if err := hit(tx.exec("DELETE FROM users WHERE id = ?", id)); err != nil {
			return err
		}
		return keepAdmin(tx)
	})
}

// SetPassword changes the password and ends all sessions of the account.
func (s *Store) SetPassword(id int64, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.accounts(func(tx conn) error {
		if err := hit(tx.exec("UPDATE users SET password = ? WHERE id = ?", hash, id)); err != nil {
			return err
		}
		_, err := tx.exec("DELETE FROM sessions WHERE user_id = ?", id)
		return err
	})
}

// ChangePassword requires the current password, if there is one.
func (s *Store) ChangePassword(id int64, old, password string) error {
	u, err := s.User(id)
	if err != nil {
		return err
	}
	if u.HasPassword && !checkPassword(u.password, old) {
		return i18n.E("error.old_password")
	}
	return s.SetPassword(id, password)
}

var ErrLogin = i18n.E("error.login")

func (s *Store) Login(name, password string) (User, error) {
	u, err := scanUser(s.db.row("SELECT "+userColumns+" FROM users u WHERE lower(u.name) = lower(?)", strings.TrimSpace(name)).Scan)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return u, err
	}
	if !checkPassword(u.password, password) || u.Disabled {
		return User{}, ErrLogin
	}
	return u, nil
}

// ResetPassword is the emergency exit on the command line.
func (s *Store) ResetPassword(name, password string) error {
	u, err := scanUser(s.db.row("SELECT "+userColumns+" FROM users u WHERE lower(u.name) = lower(?)", name).Scan)
	if err != nil {
		return err
	}
	if err := s.SetPassword(u.ID, password); err != nil {
		return err
	}
	if _, err := s.db.exec("UPDATE users SET disabled = FALSE WHERE id = ?", u.ID); err != nil {
		return err
	}
	oidc := s.Settings().OIDC
	oidc.PasswordLogin = true
	return s.SaveOIDC(oidc)
}
