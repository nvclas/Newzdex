package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/store"
)

// startLogout sets up a provider that supports both kinds of sign-out.
func startLogout(t *testing.T, change func(*store.OIDC)) (*fixture, *fakes.IdentityProvider) {
	f, provider := startSSO(t, func(o *store.OIDC) {
		o.Logout, o.BackchannelLogout = true, true
		if change != nil {
			change(o)
		}
	})
	provider.Metadata = map[string]any{"end_session_endpoint": provider.URL + "/logout", "backchannel_logout_supported": true}
	f.admin()
	return f, provider
}

func (b *browser) signOut() (redirect string) {
	b.Helper()
	response, raw := b.send("POST", "/api/v1/logout", nil)
	if response.StatusCode == http.StatusNoContent {
		return ""
	}
	_, redirect, _ = strings.Cut(string(raw), `"redirect":"`)
	redirect, _, _ = strings.Cut(redirect, `"`)
	return redirect
}

func TestSigningOutAlsoAtTheProvider(t *testing.T) {
	f, provider := startLogout(t, nil)
	b := f.browser()
	b.visit("/auth/oidc/start")
	target := b.signOut()
	if b.role() != nil {
		t.Error("session here still exists")
	}
	response, err := b.client.Get(target)
	f.check(err)
	response.Body.Close()
	if end := response.Request.URL; end.Path != "/" || end.Fragment != "/login?signed_out=1" {
		t.Errorf("ends at %s", end)
	}
	if len(provider.Logouts) != 1 {
		t.Fatalf("%d sign-outs at the provider", len(provider.Logouts))
	}
	got := provider.Logouts[0]
	if got.Get("client_id") != "indexer" || got.Get("post_logout_redirect_uri") != f.url+"/auth/oidc/logout/callback" || strings.Count(got.Get("id_token_hint"), ".") != 2 {
		t.Errorf("%v", got)
	}
}

func TestSigningOutStaysLocal(t *testing.T) {
	cases := map[string]struct {
		settings func(*store.OIDC)
		metadata map[string]any
	}{
		"switched off":                {settings: func(o *store.OIDC) { o.Logout = false }},
		"not offered by the provider": {metadata: map[string]any{}},
		"not a web address":           {metadata: map[string]any{"end_session_endpoint": "javascript:alert(1)"}},
	}
	for name, c := range cases {
		f, provider := startLogout(t, c.settings)
		if c.metadata != nil {
			provider.Metadata = c.metadata
		}
		b := f.browser()
		b.visit("/auth/oidc/start")
		if target := b.signOut(); target != "" || b.role() != nil {
			t.Errorf("%s: %q, role %v", name, target, b.role())
		}
	}

	f, provider := startLogout(t, nil)
	withPassword := f.browser()
	withPassword.api("POST", "/login", credentials{"anna", password}, 200)
	if target := withPassword.signOut(); target != "" {
		t.Errorf("sign-in with password: %q", target)
	}
	b := f.browser()
	b.visit("/auth/oidc/start")
	provider.Close() // no longer reachable, and after a restart no longer known either
	f.server.sso.forget()
	if target := b.signOut(); target != "" || b.role() != nil {
		t.Errorf("provider gone: %q, role %v", target, b.role())
	}
}

func TestPasswordChangeKeepsTheProviderSession(t *testing.T) {
	f, provider := startLogout(t, nil)
	provider.Claims["sid"] = "s1"
	b := f.browser()
	b.visit("/auth/oidc/start")
	b.api("PUT", "/account/password", passwordChange{Password: password}, 204)
	if status := f.logoutToken(provider.LogoutToken(map[string]any{"sid": "s1"}, nil)); status != 200 || b.role() != nil {
		t.Errorf("status %d, role %v", status, b.role())
	}
}

// logoutToken sends a sign-out the way the provider does.
func (f *fixture) logoutToken(token string) int {
	response, err := http.PostForm(f.url+"/auth/oidc/logout/backchannel", url.Values{"logout_token": {token}})
	f.check(err)
	response.Body.Close()
	if response.Header.Get("Cache-Control") != "no-store" {
		f.Error("answer may be cached")
	}
	return response.StatusCode
}

func TestProviderEndsSessions(t *testing.T) {
	f, provider := startLogout(t, nil)
	signIn := func(subject, session string) *browser {
		provider.Claims["sub"], provider.Claims["preferred_username"] = subject, "nutzer"+subject
		delete(provider.Claims, "sid")
		if session != "" {
			provider.Claims["sid"] = session
		}
		b := f.browser()
		b.visit("/auth/oidc/start")
		if b.role() == nil {
			t.Fatalf("sign-in of %s failed", subject)
		}
		return b
	}
	send := func(claims map[string]any) {
		t.Helper()
		if status := f.logoutToken(provider.LogoutToken(claims, nil)); status != 200 {
			t.Errorf("%v: status %d", claims, status)
		}
	}
	expect := func(what string, b *browser, signedIn bool) {
		t.Helper()
		if (b.role() != nil) != signedIn {
			t.Errorf("%s: signed in %v", what, !signedIn)
		}
	}

	phone, laptop, other := signIn("42", "s1"), signIn("42", "s2"), signIn("43", "s3")
	send(map[string]any{"sub": "42", "sid": "s1"})
	expect("device signed out", phone, false)
	expect("other device", laptop, true)
	send(map[string]any{"sid": "s2"}) // some providers only name the session
	expect("sid only", laptop, false)
	expect("foreign account", other, true)

	phone, laptop = signIn("42", "s4"), signIn("42", "s5")
	account, err := f.store.OIDCUser(store.Identity{Issuer: provider.URL, Subject: "42"}, false)
	f.check(err)
	key := f.withKey(account.ID, false)
	send(map[string]any{"sub": "42"})
	expect("signed out everywhere", phone, false)
	expect("signed out everywhere", laptop, false)
	expect("foreign account", other, true)
	key.api("GET", "/releases", nil, 200) // programs keep working

	unnamed := signIn("42", "") // the provider named no session at sign-in
	send(map[string]any{"sub": "43", "sid": "s9"})
	expect("other person", unnamed, true)
	send(map[string]any{"sub": "42", "sid": "s9"})
	expect("session without ID", unnamed, false)
	send(map[string]any{"sub": "42"}) // being signed out already is not an error
}

func TestForgedLogoutTokensAreRefused(t *testing.T) {
	f, provider := startLogout(t, nil)
	provider.Claims["sid"] = "s1"
	b := f.browser()
	b.visit("/auth/oidc/start")
	const event = "http://schemas.openid.net/event/backchannel-logout"
	target := map[string]any{"sub": "42", "sid": "s1"}
	for name, edit := range map[string]func(map[string]any){
		"foreign audience":   func(c map[string]any) { c["aud"] = "other-app" },
		"foreign issuer":     func(c map[string]any) { c["iss"] = "https://evil.example.org" },
		"expired":            func(c map[string]any) { c["exp"] = 1 },
		"without expiry":     func(c map[string]any) { delete(c, "exp") },
		"old but valid":      func(c map[string]any) { c["iat"] = c["iat"].(int64) - 3600 },
		"from the future":    func(c map[string]any) { c["iat"] = c["iat"].(int64) + 3600 },
		"without time":       func(c map[string]any) { delete(c, "iat") },
		"without ID":         func(c map[string]any) { delete(c, "jti") },
		"with nonce":         func(c map[string]any) { c["nonce"] = "x" },
		"without event":      func(c map[string]any) { delete(c, "events") },
		"other event":        func(c map[string]any) { c["events"] = map[string]any{"x": map[string]any{}} },
		"without target":     func(c map[string]any) { delete(c, "sub"); delete(c, "sid") },
		"event only as text": func(c map[string]any) { c["events"] = event },
	} {
		if status := f.logoutToken(provider.LogoutToken(target, edit)); status != 400 {
			t.Errorf("%s: status %d", name, status)
		}
	}
	signed := provider.LogoutToken(target, nil)
	head, _, _ := strings.Cut(signed, ".")
	_, rest, _ := strings.Cut(provider.LogoutToken(target, nil), ".")
	body, _, _ := strings.Cut(rest, ".")
	for name, token := range map[string]string{
		"empty": "", "nonsense": "x.y.z", "without signature": head + "." + body + ".",
		"alg none":          "eyJhbGciOiJub25lIn0." + body + ".",
		"foreign signature": head + "." + body + signed[strings.LastIndex(signed, "."):],
		"too large":         strings.Repeat("x", 100<<10),
	} {
		if status := f.logoutToken(token); status != 400 {
			t.Errorf("%s: status %d", name, status)
		}
	}
	provider.WrongKey = true
	if status := f.logoutToken(provider.LogoutToken(target, nil)); status != 400 {
		t.Errorf("foreign key: status %d", status)
	}
	provider.WrongKey = false
	if b.role() == nil {
		t.Fatal("a forgery ended the session")
	}

	genuine := provider.LogoutToken(target, nil)
	if status := f.logoutToken(genuine); status != 200 || b.role() != nil {
		t.Errorf("real token: status %d", status)
	}
	b.visit("/auth/oidc/start")
	if status := f.logoutToken(genuine); status != 400 || b.role() == nil {
		t.Errorf("intercepted token can be replayed: status %d", status)
	}

	settings := f.store.Settings().OIDC
	settings.BackchannelLogout = false
	f.check(f.store.SaveOIDC(settings))
	if status := f.logoutToken(provider.LogoutToken(target, nil)); status != 404 || b.role() == nil {
		t.Errorf("switched off: status %d", status)
	}
}

func TestIDTokensAreKeptOnlyWhenNeeded(t *testing.T) {
	f, provider := startLogout(t, func(o *store.OIDC) { o.Logout = false })
	stored := func(b *browser) string {
		address, _ := url.Parse(f.url)
		origin, err := f.store.SessionOrigin(b.client.Jar.Cookies(address)[0].Value)
		f.check(err)
		if origin.Issuer != provider.URL {
			t.Errorf("%+v", origin)
		}
		return origin.IDToken
	}
	b := f.browser()
	b.visit("/auth/oidc/start")
	if stored(b) != "" {
		t.Error("stored without need")
	}
	settings := f.store.Settings().OIDC
	settings.Logout = true
	f.check(f.store.SaveOIDC(settings))
	b.visit("/auth/oidc/start")
	if stored(b) == "" {
		t.Error("missing")
	}
	settings.Logout = false
	f.check(f.store.SaveOIDC(settings))
	if stored(b) != "" {
		t.Error("stays after switching off")
	}
}

func TestProviderTestReportsItsAbilities(t *testing.T) {
	f, _ := startLogout(t, nil)
	admin := f.browser()
	admin.api("POST", "/login", credentials{"anna", password}, 200)
	if can := admin.api("POST", "/settings/oidc/test", f.store.Settings().OIDC, 200); can["logout"] != true || can["backchannel_logout"] != true {
		t.Errorf("%v", can)
	}
}
