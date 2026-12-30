package server

import (
	"net/http"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/store"
)

func startSSO(t *testing.T, change func(*store.OIDC)) (*fixture, *fakes.IdentityProvider) {
	f := start(t)
	provider := fakes.NewIdentityProvider()
	t.Cleanup(provider.Close)
	provider.Claims = map[string]any{"sub": "42", "preferred_username": "carla", "email": "carla@example.org", "groups": []string{"familie"}}
	settings := store.OIDC{Enabled: true, Name: "SSO", Issuer: provider.URL, ClientID: "indexer", ClientSecret: "x",
		Scopes: "openid", CreateUsers: true, GroupsClaim: "groups", PasswordLogin: true}
	if change != nil {
		change(&settings)
	}
	f.check(f.store.SaveOIDC(settings))
	return f, provider
}

// visit follows all redirects and returns the last address.
func (b *browser) visit(path string) string {
	b.Helper()
	response, _ := b.send("GET", path, nil)
	location := response.Request.URL
	return location.Path + "#" + location.Fragment
}

func (b *browser) role() any {
	user, _ := b.api("GET", "/session", nil, 200)["user"].(map[string]any)
	return user["role"]
}

func TestSSOCreatesAccountAndSignsIn(t *testing.T) {
	f, _ := startSSO(t, nil)
	f.admin()
	b := f.browser()
	if end := b.visit("/auth/oidc/start"); end != "/#" {
		t.Fatal(end)
	}
	if account := b.api("GET", "/account", nil, 200); account["name"] != "carla" || account["role"] != "user" || account["has_oidc"] != true {
		t.Errorf("%v", account)
	}
	f.browser().visit("/auth/oidc/start") // second sign-in, same account
	users, err := f.store.Users()
	f.check(err)
	if len(users) != 2 {
		t.Errorf("%d accounts", len(users))
	}
}

func TestSSOGroupsDecideAboutAccessAndRole(t *testing.T) {
	f, provider := startSSO(t, func(o *store.OIDC) {
		o.AllowedGroups, o.AdminGroups = []string{"freunde"}, []string{"technik"}
	})
	f.admin()
	b := f.browser()
	if end := b.visit("/auth/oidc/start"); !strings.HasSuffix(end, "error=not_allowed") {
		t.Error(end)
	}
	for _, step := range []struct{ group, role string }{{"technik", "admin"}, {"freunde", "user"}} {
		provider.Claims["groups"] = []string{step.group}
		b.visit("/auth/oidc/start")
		if got := b.role(); got != step.role {
			t.Errorf("group %s: role %v", step.group, got)
		}
	}
}

func TestSSOWithoutAutomaticAccounts(t *testing.T) {
	f, _ := startSSO(t, func(o *store.OIDC) { o.CreateUsers = false })
	admin := f.admin()
	if end := f.browser().visit("/auth/oidc/start"); !strings.HasSuffix(end, "error=no_account") {
		t.Error(end)
	}
	if end := admin.visit("/auth/oidc/start?link=1"); end != "/#/account" {
		t.Error(end)
	}
	b := f.browser()
	b.visit("/auth/oidc/start")
	if got := b.role(); got != "admin" {
		t.Errorf("linked account: %v", got)
	}
}

func TestSSORejectsForgedTokens(t *testing.T) {
	f, provider := startSSO(t, nil)
	f.admin()
	forgeries := map[string]func(){
		"foreign key":      func() { provider.WrongKey = true },
		"foreign audience": func() { provider.Tamper = func(c map[string]any) { c["aud"] = "other-app" } },
		"foreign issuer":   func() { provider.Tamper = func(c map[string]any) { c["iss"] = "https://evil.example.org" } },
		"expired":          func() { provider.Tamper = func(c map[string]any) { c["exp"] = 1 } },
		"old nonce":        func() { provider.Tamper = func(c map[string]any) { c["nonce"] = "alt" } },
	}
	for name, forge := range forgeries {
		provider.WrongKey, provider.Tamper = false, nil
		forge()
		b := f.browser()
		if end := b.visit("/auth/oidc/start"); !strings.HasSuffix(end, "error=failed") || b.role() != nil {
			t.Errorf("%s was accepted: %s", name, end)
		}
	}
}

// An attacker must not be able to slip someone their own half-finished sign-in.
func TestSSOCallbackNeedsTheSameBrowser(t *testing.T) {
	f, _ := startSSO(t, nil)
	f.admin()
	// begin starts a sign-in and intercepts the return address before it is used
	begin := func(b *browser) (callback string) {
		b.client.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
			if strings.HasPrefix(r.URL.Path, "/auth/oidc/callback") {
				callback = r.URL.RequestURI()
				return http.ErrUseLastResponse
			}
			return nil
		}
		b.send("GET", "/auth/oidc/start", nil)
		b.client.CheckRedirect = nil
		return callback
	}
	attacker, victim, bystander := f.browser(), f.browser(), f.browser()
	begin(victim) // also has a sign-in under way
	for name, b := range map[string]*browser{"with a sign-in of their own": victim, "without": bystander} {
		if end := b.visit(begin(attacker)); !strings.HasSuffix(end, "error=expired") || b.role() != nil {
			t.Errorf("%s: %s", name, end)
		}
	}
}

func TestSSOOnlyLoginNeedsLinkedAdmin(t *testing.T) {
	f, _ := startSSO(t, nil)
	admin := f.admin()
	only := f.store.Settings().OIDC
	only.PasswordLogin = false
	admin.api("PUT", "/settings/oidc", only, 400)
	admin.visit("/auth/oidc/start?link=1")
	admin.api("PUT", "/settings/oidc", only, 204)
	f.browser().api("POST", "/login", credentials{"anna", password}, 403)
}

func TestBlockedAccountCannotUseSSO(t *testing.T) {
	f, _ := startSSO(t, nil)
	f.admin()
	f.browser().visit("/auth/oidc/start")
	f.check(f.store.UpdateUser(2, "user", true))
	if end := f.browser().visit("/auth/oidc/start"); !strings.HasSuffix(end, "error=blocked") {
		t.Error(end)
	}
}

func TestSSOWithTheNameOfAnExistingAccount(t *testing.T) {
	f, provider := startSSO(t, nil)
	admin := f.admin() // called anna
	provider.Claims["preferred_username"] = "Anna"
	accounts := func() int {
		users, err := f.store.Users()
		f.check(err)
		return len(users)
	}
	b := f.browser()
	if end := b.visit("/auth/oidc/start"); end != "/#/login?error=exists" || b.role() != nil || accounts() != 1 {
		t.Fatalf("%s, %v, %d accounts", end, b.role(), accounts())
	}
	b.api("POST", "/login", credentials{"anna", password}, 200)
	if end := b.visit("/auth/oidc/start?link=1"); end != "/#/account" {
		t.Error(end)
	}
	again := f.browser()
	if again.visit("/auth/oidc/start"); again.role() != "admin" || accounts() != 1 {
		t.Errorf("%v, %d accounts", again.role(), accounts())
	}

	// Someone else with the same name gets an account of their own on request
	admin.api("DELETE", "/account/oidc", nil, 204)
	other := f.browser()
	if other.visit("/auth/oidc/start?separate=1"); other.api("GET", "/account", nil, 200)["name"] != "Anna-2" || accounts() != 2 {
		t.Errorf("%d accounts", accounts())
	}

	// Without password sign-in nobody could prove anything
	f.check(f.store.DeleteUser(2))
	settings := f.store.Settings().OIDC
	settings.PasswordLogin, settings.AutoLogin = false, true
	f.check(f.store.SaveOIDC(settings))
	if end := f.browser().visit("/auth/oidc/start"); end != "/#" || accounts() != 2 {
		t.Errorf("%s, %d accounts", end, accounts())
	}
	if session := f.browser().api("GET", "/session", nil, 200); session["auto_login"] != true || session["password_login"] != false {
		t.Errorf("%v", session)
	}

	settings.PasswordLogin, settings.CreateUsers = true, false
	f.check(f.store.SaveOIDC(settings))
	f.check(f.store.DeleteUser(3))
	if end := f.browser().visit("/auth/oidc/start"); !strings.HasSuffix(end, "error=exists_only") {
		t.Error(end)
	}
}

func TestSSOLinksExistingAccountsOnRequest(t *testing.T) {
	f, provider := startSSO(t, func(o *store.OIDC) { o.LinkUsers = true })
	f.admin() // called anna, without an email address
	provider.Claims["preferred_username"] = "Anna"
	b := f.browser()
	if end := b.visit("/auth/oidc/start"); end != "/#" || b.role() != "admin" {
		t.Errorf("%s, %v", end, b.role())
	}

	// The next one with this name must not get into the account
	provider.Claims["sub"] = "43"
	other := f.browser()
	if end := other.visit("/auth/oidc/start"); end != "/#" || other.role() != "user" {
		t.Errorf("%s, %v", end, other.role())
	}

	_, err := f.store.CreateUser(store.NewUser{Name: "dora", Email: "dora@example.org", Password: password}, false)
	f.check(err)
	provider.Claims = map[string]any{"sub": "44", "preferred_username": "d", "email": "dora@example.org", "email_verified": "true"}
	dora := f.browser()
	if dora.visit("/auth/oidc/start"); dora.api("GET", "/account", nil, 200)["name"] != "dora" {
		t.Error("verified email address was ignored")
	}
}
