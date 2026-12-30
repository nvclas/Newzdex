package store

import (
	"strings"
	"time"
	"unicode/utf8"

	"newzdex/internal/i18n"
)

type APIKey struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Hint     string `json:"hint"`
	Manage   bool   `json:"manage"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"last_used"`
}

func (s *Store) APIKeys(user int64) ([]APIKey, error) {
	keys := []APIKey{}
	err := s.db.each(func(scan func(...any) error) error {
		var k APIKey
		err := scan(&k.ID, &k.Name, &k.Hint, &k.Manage, &k.Created, &k.LastUsed)
		keys = append(keys, k)
		return err
	}, "SELECT id, name, hint, manage, created, last_used FROM api_keys WHERE user_id = ? ORDER BY created DESC, id DESC", user)
	return keys, err
}

// CreateAPIKey returns the key in plain text; afterwards only its hash is known.
func (s *Store) CreateAPIKey(user int64, name string, manage bool) (string, error) {
	if name = strings.TrimSpace(name); name == "" || utf8.RuneCountInString(name) > 64 {
		return "", i18n.E("error.key_name")
	}
	token := newToken("ui_")
	err := s.accounts(func(tx conn) error {
		var count int
		if err := tx.row("SELECT count(*) FROM api_keys WHERE user_id = ?", user).Scan(&count); err != nil {
			return err
		}
		if count >= 50 {
			return i18n.E("error.key_count")
		}
		_, err := tx.exec("INSERT INTO api_keys (user_id, name, token, hint, manage, created) VALUES (?,?,?,?,?,?)",
			user, name, tokenHash(token), token[:9], manage, time.Now().Unix())
		return err
	})
	return token, err
}

func (s *Store) DeleteAPIKey(user, key int64) error {
	return hit(s.db.exec("DELETE FROM api_keys WHERE id = ? AND user_id = ?", key, user))
}

// KeyUser checks an API key and records when it was last used.
func (s *Store) KeyUser(token string) (u User, manage bool, err error) {
	if token == "" {
		return u, false, ErrNotFound
	}
	var id, lastUsed int64
	u, err = scanUser(s.db.row("SELECT "+userColumns+", k.id, k.manage, k.last_used FROM api_keys k JOIN users u ON u.id = k.user_id"+
		" WHERE k.token = ? AND NOT u.disabled", tokenHash(token)).Scan, &id, &manage, &lastUsed)
	if now := time.Now().Unix(); err == nil && now-lastUsed > 60 {
		if _, err := s.db.exec("UPDATE api_keys SET last_used = ? WHERE id = ?", now, id); err != nil {
			return u, manage, err
		}
	}
	return u, manage, err
}
