package store

import (
	"errors"
	"testing"
)

func newUser(t *testing.T, s *Store, name string, first bool) User {
	t.Helper()
	u, err := s.CreateUser(NewUser{Name: name, Password: "long password"}, first)
	check(t, err)
	return u
}

func TestOnlyTheFirstAccountBecomesAdminBySetup(t *testing.T) {
	s := open(t)
	if first := newUser(t, s, "anna", true); !first.Admin() {
		t.Error("first account is not an administrator")
	}
	if _, err := s.CreateUser(NewUser{Name: "eve", Password: "long password"}, true); err == nil {
		t.Error("second setup is possible")
	}
	if second := newUser(t, s, "bert", false); second.Admin() {
		t.Error("second account is an administrator")
	}
	if _, err := s.CreateUser(NewUser{Name: "ANNA", Password: "long password"}, false); err == nil {
		t.Error("name was given twice")
	}
}

func TestLogin(t *testing.T) {
	s := open(t)
	newUser(t, s, "anna", true)
	bert := newUser(t, s, "bert", false)
	if _, err := s.Login("Anna", "long password"); err != nil {
		t.Error(err)
	}
	check(t, s.UpdateUser(bert.ID, "user", true))
	for _, c := range [][2]string{{"anna", "wrong"}, {"anna", ""}, {"niemand", "long password"}, {"bert", "long password"}} {
		if _, err := s.Login(c[0], c[1]); !errors.Is(err, ErrLogin) {
			t.Errorf("%q: %v", c, err)
		}
	}
	if _, err := s.CreateUser(NewUser{Name: "carl", Password: "kurz"}, false); err == nil {
		t.Error("short password accepted")
	}
}

func TestLastAdminCannotBeRemoved(t *testing.T) {
	s := open(t)
	anna := newUser(t, s, "anna", true)
	for name, action := range map[string]func() error{
		"deleted": func() error { return s.DeleteUser(anna.ID) }, "blocked": func() error { return s.UpdateUser(anna.ID, "admin", true) },
		"demoted": func() error { return s.UpdateUser(anna.ID, "user", false) },
	} {
		if action() == nil {
			t.Errorf("last administrator account could be %s", name)
		}
	}
	if u, err := s.User(anna.ID); err != nil || !u.Admin() || u.Disabled {
		t.Errorf("%+v %v", u, err)
	}
}

func TestSessionsEndWithPasswordChangeAndBlocking(t *testing.T) {
	s := open(t)
	newUser(t, s, "anna", true)
	bert := newUser(t, s, "bert", false)
	session := func() string {
		token, _, err := s.CreateSession(bert.ID, Origin{})
		check(t, err)
		return token
	}
	token := session()
	if u, err := s.SessionUser(token); err != nil || u.ID != bert.ID {
		t.Fatal(u, err)
	}
	check(t, s.SetPassword(bert.ID, "a different one"))
	if _, err := s.SessionUser(token); !errors.Is(err, ErrNotFound) {
		t.Error("session survives a change of password")
	}
	token = session()
	check(t, s.UpdateUser(bert.ID, "user", true))
	if _, err := s.SessionUser(token); !errors.Is(err, ErrNotFound) {
		t.Error("session survives being blocked")
	}
}

func TestAPIKeysBelongToAccounts(t *testing.T) {
	s := open(t)
	anna, bert := newUser(t, s, "anna", true), newUser(t, s, "bert", false)
	key, err := s.CreateAPIKey(bert.ID, "Prowlarr", false)
	check(t, err)
	if u, manage, err := s.KeyUser(key); err != nil || u.ID != bert.ID || manage {
		t.Fatal(u, manage, err)
	}
	keys, err := s.APIKeys(bert.ID)
	check(t, err)
	if len(keys) != 1 || keys[0].Hint != key[:9] {
		t.Errorf("%+v", keys)
	}
	var stored int
	check(t, s.db.row("SELECT count(*) FROM api_keys WHERE strpos(token::text, ?) > 0", key).Scan(&stored))
	if stored != 0 {
		t.Error("key is stored as plain text in the database")
	}
	if err := s.DeleteAPIKey(anna.ID, keys[0].ID); !errors.Is(err, ErrNotFound) {
		t.Error("someone else's key could be deleted")
	}
	check(t, s.DeleteAPIKey(bert.ID, keys[0].ID))
	for _, token := range []string{key, "", "ui_falsch"} {
		if _, _, err := s.KeyUser(token); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q is still valid", token)
		}
	}
}

func TestOIDCNeverTakesOverExistingAccounts(t *testing.T) {
	s := open(t)
	anna := newUser(t, s, "anna", true)
	stranger := Identity{Issuer: "https://id", Subject: "1", Name: "anna", Email: "anna@example.org"}
	if _, err := s.OIDCUser(stranger, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("created without permission: %v", err)
	}
	u, err := s.OIDCUser(stranger, true)
	check(t, err)
	if u.ID == anna.ID || u.Admin() || u.Name != "anna-2" {
		t.Errorf("%+v", u)
	}
	again, err := s.OIDCUser(stranger, false)
	check(t, err)
	if again.ID != u.ID {
		t.Error("second sign-in ends up in another account")
	}
	check(t, s.SetPassword(u.ID, "long password"))
	if s.LinkOIDC(anna.ID, stranger) == nil {
		t.Error("identity of an account with its own password could be linked")
	}
}

func TestLinkingMergesAnAccidentalSecondAccount(t *testing.T) {
	s := open(t)
	admin := newUser(t, s, "admin", true)
	id := Identity{Issuer: "https://id", Subject: "1", Name: "Admin", Role: "admin"}
	if found, err := s.Namesake(id); err != nil || !found {
		t.Errorf("namesake is not recognized: %v, %v", found, err)
	}
	second, err := s.OIDCUser(id, true)
	check(t, err)
	key, err := s.CreateAPIKey(second.ID, "Prowlarr", false)
	check(t, err)
	session, _, err := s.CreateSession(second.ID, Origin{})
	check(t, err)

	check(t, s.UpdateUser(second.ID, "admin", true))
	if s.LinkOIDC(admin.ID, id) == nil {
		t.Error("a blocked account came back through linking")
	}
	check(t, s.UpdateUser(second.ID, "admin", false))
	check(t, s.LinkOIDC(admin.ID, id))

	users, err := s.Users()
	check(t, err)
	if len(users) != 1 || users[0].ID != admin.ID || !users[0].HasOIDC || !users[0].HasPassword {
		t.Errorf("%+v", users)
	}
	if u, _, err := s.KeyUser(key); err != nil || u.ID != admin.ID {
		t.Errorf("key got lost: %+v, %v", u, err)
	}
	if _, err := s.SessionUser(session); err == nil {
		t.Error("session of the second account is still valid")
	}
	if u, err := s.OIDCUser(id, true); err != nil || u.ID != admin.ID {
		t.Errorf("%+v, %v", u, err)
	}
	if found, _ := s.Namesake(id); found {
		t.Error("linked account still counts as a namesake")
	}
}

func TestAdoptingAccountsByEmailOrName(t *testing.T) {
	for name, c := range map[string]struct {
		id   Identity
		want string
	}{
		"by name, whatever the case":    {Identity{Username: "ANNA"}, "anna"},
		"verified email goes first":     {Identity{Username: "anna", Email: "Berta@Example.org", EmailVerified: true}, "berta"},
		"email that is not verified":    {Identity{Username: "nobody", Email: "berta@example.org"}, ""},
		"address used twice":            {Identity{Username: "nobody", Email: "both@example.org", EmailVerified: true}, ""},
		"no address at all":             {Identity{Username: "nobody", EmailVerified: true}, ""},
		"name that was pieced together": {Identity{Name: "anna"}, ""},
		"blocked account":               {Identity{Username: "blocked"}, ""},
		"account of someone else":       {Identity{Username: "linked"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			newUser(t, s, "root", true)
			for user, email := range map[string]string{"anna": "", "berta": "berta@example.org", "c1": "both@example.org", "c2": "both@example.org", "blocked": "", "linked": ""} {
				u, err := s.CreateUser(NewUser{Name: user, Email: email, Password: "long password"}, false)
				check(t, err)
				if user == "blocked" {
					check(t, s.UpdateUser(u.ID, "user", true))
				}
				if user == "linked" {
					check(t, s.LinkOIDC(u.ID, Identity{Issuer: "https://id", Subject: "other"}))
				}
			}
			c.id.Issuer, c.id.Subject = "https://id", "1"
			check(t, s.AdoptOIDC(c.id))
			check(t, s.AdoptOIDC(c.id)) // the second time everything stays
			u, err := s.OIDCUser(c.id, false)
			if c.want == "" && !errors.Is(err, ErrNotFound) || c.want != "" && (err != nil || u.Name != c.want) {
				t.Errorf("%q, %v", u.Name, err)
			}
		})
	}
}

func TestOIDCRoles(t *testing.T) {
	s := open(t)
	anna := newUser(t, s, "anna", true)
	check(t, s.LinkOIDC(anna.ID, Identity{Issuer: "https://id", Subject: "anna"}))
	u, err := s.OIDCUser(Identity{Issuer: "https://id", Subject: "anna", Role: "user"}, false)
	check(t, err)
	if !u.Admin() {
		t.Error("last administrator account was demoted")
	}
	bert, err := s.OIDCUser(Identity{Issuer: "https://id", Subject: "bert", Name: "bert", Role: "admin"}, true)
	check(t, err)
	if !bert.Admin() {
		t.Error("role was not taken over from the provider")
	}
	if u, _ = s.OIDCUser(Identity{Issuer: "https://id", Subject: "anna", Role: "user"}, false); u.Admin() {
		t.Error("role was not withdrawn by the provider")
	}
}

func TestResetPasswordReopensLogin(t *testing.T) {
	s := open(t)
	newUser(t, s, "anna", true)
	check(t, s.SaveOIDC(OIDC{Enabled: true, Issuer: "https://id", ClientID: "x"}))
	if s.Settings().OIDC.PasswordLogin {
		t.Fatal("password sign-in should be off")
	}
	check(t, s.ResetPassword("anna", "brand new password"))
	if !s.Settings().OIDC.PasswordLogin {
		t.Error("password sign-in is still off")
	}
	if _, err := s.Login("anna", "brand new password"); err != nil {
		t.Error(err)
	}
}
