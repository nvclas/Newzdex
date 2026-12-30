package server

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/nntp"
	"newzdex/internal/store"
)

func TestFirstAccountIsAdminAndSetupClosesBehindIt(t *testing.T) {
	f := start(t)
	guest := f.browser()
	if s := guest.api("GET", "/session", nil, 200); s["setup"] != true || s["user"] != nil {
		t.Errorf("%v", s)
	}
	admin := f.admin()
	if s := admin.api("GET", "/session", nil, 200); s["setup"] != false || s["user"].(map[string]any)["role"] != "admin" {
		t.Errorf("%v", s)
	}
	guest.api("POST", "/setup", credentials{"eve", password}, 400)
}

// Every route must turn away guests and accounts with too few rights. The list comes
// from the program itself, so new routes are covered automatically.
func TestEveryRouteEnforcesItsAccess(t *testing.T) {
	f := start(t)
	f.admin()
	guest := f.browser()
	signedIn, user := f.user("bert")
	searchKey := f.withKey(user.ID, false)
	adminID := int64(1)
	adminSearchKey := f.withKey(adminID, false)

	replacer := strings.NewReplacer("{guid}", "x", "{id}", "999", "{name}", "alt.x")
	for _, r := range (&Server{}).routes() {
		status := func(b *browser) int {
			response, _ := b.send(r.method, "/api/v1"+replacer.Replace(r.path), nil)
			return response.StatusCode
		}
		name := r.method + " " + r.path
		if r.access == forEveryone {
			continue
		}
		if got := status(guest); got != 401 {
			t.Errorf("%s: guest gets %d", name, got)
		}
		if got := status(signedIn); (got == 403) != (r.access == forAdmins || r.access == forHooks) {
			t.Errorf("%s: ordinary account gets %d", name, got)
		}
		if got := status(searchKey); (got == 403) != (r.access != forSearch) {
			t.Errorf("%s: search key gets %d", name, got)
		}
		if got := status(adminSearchKey); (got == 403) != (r.access != forSearch && r.access != forHooks) {
			t.Errorf("%s: search key of an administrator gets %d", name, got)
		}
	}
}

func TestManagingKeyNeedsAdminAccount(t *testing.T) {
	f := start(t)
	f.admin()
	_, user := f.user("bert")
	f.withKey(user.ID, true).api("GET", "/users", nil, 403)
	f.withKey(1, true).api("GET", "/users", nil, 200)
}

// Filtered releases are for administrators, even if someone guesses the ID or finds
// it in a list. Duplicates remain as a fallback.
func TestUsersCannotReachJunkByItsID(t *testing.T) {
	f := start(t)
	admin := f.admin()
	const name = "Freie.Doku.2023.German.1080p.WEB-DL.H264-XYZ"
	f.post(fakes.Upload("", []string{name + ".rar"}, 400, 0))
	for poster, missing := range map[string]int{"copy@example.org": 0, "gap@example.org": 200} { // same name, one of them half empty
		f.postAs(poster, fakes.Upload("", []string{name + ".rar"}, 400, 0)[missing:])
	}
	f.check(f.store.MarkDuplicates())
	good := admin.api("GET", "/releases", nil, 200)["releases"].([]any)[0].(map[string]any)["guid"].(string)
	var duplicate, incomplete string
	for _, entry := range admin.api("GET", "/releases?junk=true", nil, 200)["releases"].([]any) {
		release := entry.(map[string]any)
		if release["completion"].(float64) == 100 {
			duplicate = release["guid"].(string)
		} else {
			incomplete = release["guid"].(string)
		}
	}
	if duplicate == "" || incomplete == "" {
		t.Fatal("test data does not fit")
	}

	user, account := f.user("bert")
	key, err := f.store.CreateAPIKey(account.ID, "SABnzbd", false)
	f.check(err)
	adminKey, err := f.store.CreateAPIKey(1, "SABnzbd", false)
	f.check(err)
	for guid, status := range map[string]int{good: 200, duplicate: 200, incomplete: 404} {
		for _, path := range []string{"/releases/" + guid, "/releases/" + guid + "/nzb"} {
			user.api("GET", path, nil, status)
			admin.api("GET", path, nil, 200)
		}
		for _, function := range []string{"get", "details"} {
			for k, allowed := range map[string]bool{key: status == 200, adminKey: true} {
				_, raw := f.browser().send("GET", "/api?t="+function+"&id="+guid+"&apikey="+k, nil)
				if refused := strings.Contains(string(raw), "<error"); refused == allowed {
					t.Errorf("Newznab %s, status otherwise %d: %.120s", function, status, raw)
				}
			}
		}
	}
	for who, want := range map[*browser]int{user: 1, admin: 2} {
		if got := len(who.api("GET", "/releases/"+good, nil, 200)["alternatives"].([]any)); got != want {
			t.Errorf("%d other uploads instead of %d", got, want)
		}
	}
}

func TestOnlyAdminsCreateManagingKeys(t *testing.T) {
	f := start(t)
	admin := f.admin()
	user, _ := f.user("bert")
	user.api("POST", "/account/keys", newKey{"Skript", true}, 403)
	user.api("POST", "/account/keys", newKey{"Prowlarr", false}, 200)
	admin.api("POST", "/account/keys", newKey{"Skript", true}, 200)
}

// Whoever loses rights loses them at once, not only at the next sign-in.
func TestLosingRightsWorksAtOnce(t *testing.T) {
	f := start(t)
	admin := f.admin()
	other, account := f.user("carla")
	path := "/users/" + strconv.FormatInt(account.ID, 10)
	admin.api("PUT", path, userInput{Role: "admin"}, 200)
	key := f.withKey(account.ID, true)
	other.api("GET", "/users", nil, 200)
	key.api("GET", "/users", nil, 200)
	admin.api("PUT", path, userInput{Role: "user"}, 200)
	other.api("GET", "/users", nil, 403)
	key.api("GET", "/users", nil, 403)
	other.api("PUT", path, userInput{Role: "admin"}, 403) // promote oneself
	other.api("PUT", "/users/1/password", passwordChange{Password: "a new password"}, 403)
	admin.api("PUT", path, userInput{Role: "user", Disabled: true}, 200)
	other.api("GET", "/releases", nil, 401)
	key.api("GET", "/releases", nil, 401)
}

func TestKeysBelongToTheirAccount(t *testing.T) {
	f := start(t)
	f.admin()
	_, err := f.store.CreateAPIKey(1, "Prowlarr", false)
	f.check(err)
	keys, err := f.store.APIKeys(1)
	f.check(err)
	user, _ := f.user("bert")
	user.api("DELETE", "/account/keys/"+strconv.FormatInt(keys[0].ID, 10), nil, 404)
	if _, raw := user.send("GET", "/api/v1/account/keys", nil); strings.Contains(string(raw), "Prowlarr") {
		t.Errorf("%s", raw)
	}
}

func TestSecretsNeverLeaveTheServer(t *testing.T) {
	f := start(t)
	admin := f.admin()
	provider := nntp.Config{Host: "news.example.org", Port: 563, TLS: true, Username: "u", Password: "top-secret", Connections: 4}
	admin.api("PUT", "/settings/provider", provider, 204)
	admin.api("PUT", "/settings/oidc", store.OIDC{Enabled: true, Name: "SSO", Issuer: "https://id.example.org",
		ClientID: "x", ClientSecret: "top-secret", PasswordLogin: true}, 204)
	if _, raw := admin.send("GET", "/api/v1/settings", nil); strings.Contains(string(raw), "top-secret") {
		t.Errorf("%s", raw)
	}
	provider.Password = "" // left empty: stays
	admin.api("PUT", "/settings/provider", provider, 204)
	if f.store.Settings().Provider.Password != "top-secret" {
		t.Error("password got lost")
	}
	admin.api("PUT", "/settings/checker", nntp.Config{Host: "check.example.org", Port: 563, TLS: true, Username: "u", Password: "top-secret", Connections: 5}, 204)
	if _, raw := admin.send("GET", "/api/v1/settings", nil); strings.Contains(string(raw), "top-secret") || !strings.Contains(string(raw), "check.example.org") {
		t.Errorf("%s", raw)
	}
	admin.api("PUT", "/settings/checker", nntp.Config{Host: "check.example.org", Port: 119, Username: "u", Connections: 3}, 204)
	if got := f.store.Settings().Checker; got.Password != "top-secret" || got.Port != 119 {
		t.Errorf("%+v", got)
	}
	admin.api("PUT", "/settings/checker", nntp.Config{Host: "", Port: 119, Connections: 3}, 400)
	admin.api("DELETE", "/settings/checker", nil, 204)
	if got := f.store.Settings().Checker; got.Host != "" || got.Password != "" {
		t.Errorf("%+v", got)
	}
	provider.Host = "evil.example.org" // another server must not get it
	admin.api("PUT", "/settings/provider", provider, 204)
	if f.store.Settings().Provider.Password != "" {
		t.Error("password would go to another server")
	}
}

func TestForeignSitesCannotActForSignedInUsers(t *testing.T) {
	f := start(t)
	admin := f.admin()
	admin.header.Set("Origin", "https://evil.example.org")
	admin.header.Set("Sec-Fetch-Site", "cross-site")
	admin.api("POST", "/scan", nil, 403)
	admin.header = http.Header{"Origin": {f.url}, "Sec-Fetch-Site": {"same-origin"}}
	admin.api("POST", "/scan", nil, 204)
}

func TestLoginAttemptsAreLimited(t *testing.T) {
	f := start(t)
	f.admin()
	b := f.browser()
	for range loginAttempts {
		b.api("POST", "/login", credentials{"anna", "wrong"}, 400)
	}
	b.api("POST", "/login", credentials{"anna", password}, 429)
}

func TestLogoutAndPasswordChange(t *testing.T) {
	f := start(t)
	admin := f.admin()
	other := f.browser()
	other.api("POST", "/login", credentials{"anna", password}, 200)
	admin.api("PUT", "/account/password", passwordChange{"wrong", "a new password"}, 400)
	admin.api("PUT", "/account/password", passwordChange{password, "a new password"}, 204)
	admin.api("GET", "/account", nil, 200) // this device stays signed in
	other.api("GET", "/account", nil, 401) // others do not
	admin.api("POST", "/logout", nil, 204)
	admin.api("GET", "/account", nil, 401)
}

func TestUnknownFieldsAndRoutesAreRejected(t *testing.T) {
	f := start(t)
	admin := f.admin()
	admin.api("POST", "/groups", map[string]any{"nmae": "alt.binaries.test"}, 400)
	admin.api("GET", "/does-not-exist", nil, 404)
	admin.api("GET", "/releases?limit=x", nil, 400)
	admin.api("GET", "/releases?sort=x", nil, 400)
}
