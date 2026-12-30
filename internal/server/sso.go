package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"newzdex/internal/store"
)

const (
	flowCookie   = "oidc_state"
	flowLifetime = 10 * time.Minute
)

// flow is a sign-in at the OIDC provider that has begun.
type flow struct {
	nonce, verifier string
	link            int64 // account to be linked; 0 = sign-in
	separate        bool  // create an account even if there is one with the same name
	expires         time.Time
}

type sso struct {
	mu       sync.Mutex
	flows    map[string]flow
	logouts  map[string]time.Time // accepted logout tokens, see logout.go
	issuer   string
	provider *oidc.Provider
}

func newSSO() *sso { return &sso{flows: map[string]flow{}, logouts: map[string]time.Time{}} }

func (s *sso) forget() {
	s.mu.Lock()
	s.provider = nil
	s.mu.Unlock()
}

func (s *sso) begin(link int64, separate bool) (state string, f flow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for key, old := range s.flows {
		if now.After(old.expires) || len(s.flows) > 1000 {
			delete(s.flows, key)
		}
	}
	state = rand.Text()
	f = flow{rand.Text(), oauth2.GenerateVerifier(), link, separate, now.Add(flowLifetime)}
	s.flows[state] = f
	return state, f
}

func (s *sso) end(state string) (flow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.flows[state]
	delete(s.flows, state)
	return f, ok && time.Now().Before(f.expires)
}

func (s *sso) discovered(ctx context.Context, issuer string) (*oidc.Provider, error) {
	s.mu.Lock()
	cached := s.provider
	if s.issuer != issuer {
		cached = nil
	}
	s.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	provider, err := discover(ctx, issuer)
	if err == nil {
		s.mu.Lock()
		s.provider, s.issuer = provider, issuer
		s.mu.Unlock()
	}
	return provider, err
}

var ssoClient = &http.Client{Timeout: 15 * time.Second}

// discover reads /.well-known/openid-configuration of the provider. The context only
// determines the HTTP client, so that later requests for keys do not depend on the
// first request.
func discover(_ context.Context, issuer string) (*oidc.Provider, error) {
	return oidc.NewProvider(oidc.ClientContext(context.Background(), ssoClient), issuer)
}

func (s *Server) callbackURL(r *http.Request) string { return s.baseURL(r) + "/auth/oidc/callback" }

func (s *Server) oauthConfig(r *http.Request, provider *oidc.Provider) *oauth2.Config {
	settings := s.store.Settings().OIDC
	return &oauth2.Config{ClientID: settings.ClientID, ClientSecret: settings.ClientSecret,
		Endpoint: provider.Endpoint(), RedirectURL: s.callbackURL(r), Scopes: strings.Fields(settings.Scopes)}
}

// startSSO sends the browser to the provider. With ?link=1 the account that is
// signed in gets linked instead.
func (s *Server) startSSO(w http.ResponseWriter, r *http.Request) {
	settings := s.store.Settings().OIDC
	if !settings.Enabled {
		s.ssoFailed(w, r, "disabled", nil)
		return
	}
	link := int64(0)
	if r.URL.Query().Get("link") != "" {
		user, manage, err := s.identify(r)
		if err != nil || !manage {
			s.ssoFailed(w, r, "failed", err)
			return
		}
		link = user.ID
	}
	provider, err := s.sso.discovered(r.Context(), settings.Issuer)
	if err != nil {
		s.ssoFailed(w, r, "unreachable", err)
		return
	}
	state, f := s.sso.begin(link, r.URL.Query().Get("separate") != "")
	http.SetCookie(w, s.cookie(r, flowCookie, state, int(flowLifetime.Seconds())))
	http.Redirect(w, r, s.oauthConfig(r, provider).AuthCodeURL(state, oidc.Nonce(f.nonce),
		oauth2.S256ChallengeOption(f.verifier)), http.StatusFound)
}

// finishSSO receives the browser after signing in at the provider.
func (s *Server) finishSSO(w http.ResponseWriter, r *http.Request) {
	params, settings := r.URL.Query(), s.store.Settings().OIDC
	cookie, err := r.Cookie(flowCookie)
	http.SetCookie(w, s.cookie(r, flowCookie, "", -1))
	f, known := s.sso.end(params.Get("state"))
	if err != nil || !known || cookie.Value != params.Get("state") || !settings.Enabled {
		s.ssoFailed(w, r, "expired", err)
		return
	}
	if code := params.Get("error"); code != "" {
		s.ssoFailed(w, r, "denied", fmt.Errorf("provider reports %q", code))
		return
	}
	identity, origin, allowed, err := s.exchange(r, settings, f, params.Get("code"))
	if err != nil {
		s.ssoFailed(w, r, "failed", err)
		return
	}
	if !allowed {
		s.ssoFailed(w, r, "not_allowed", nil)
		return
	}
	if f.link != 0 {
		if err := s.store.LinkOIDC(f.link, identity); err != nil {
			s.ssoFailed(w, r, "taken", err)
			return
		}
		http.Redirect(w, r, "/#/account", http.StatusFound)
		return
	}
	if settings.LinkUsers && !f.separate {
		if err := s.store.AdoptOIDC(identity); err != nil {
			s.ssoFailed(w, r, "failed", err)
			return
		}
	}
	if settings.PasswordLogin && !f.separate { // instead of silently creating a second account
		if namesake, err := s.store.Namesake(identity); err != nil {
			s.ssoFailed(w, r, "failed", err)
			return
		} else if namesake {
			s.ssoFailed(w, r, map[bool]string{true: "exists", false: "exists_only"}[settings.CreateUsers], nil)
			return
		}
	}
	user, err := s.store.OIDCUser(identity, settings.CreateUsers)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.ssoFailed(w, r, "no_account", nil)
	case err != nil:
		s.ssoFailed(w, r, "failed", err)
	case user.Disabled:
		s.ssoFailed(w, r, "blocked", nil)
	default:
		if err := s.startSession(w, r, user, origin); err != nil {
			s.ssoFailed(w, r, "failed", err)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

// ssoFailed shows the sign-in page with an error code. Only the interface knows the
// text for it, so nobody can plant their own text through the link.
func (s *Server) ssoFailed(w http.ResponseWriter, r *http.Request, code string, err error) {
	if err != nil {
		log.Printf("OIDC: %v", err)
	}
	http.Redirect(w, r, "/#/login?error="+url.QueryEscape(code), http.StatusFound)
}

type claims struct {
	Username string `json:"preferred_username"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Verified any    `json:"email_verified"` // some providers send "true" as a string
}

// exchange trades the code for a verified ID token and reads from it who is signing
// in and whether this person may enter.
func (s *Server) exchange(r *http.Request, settings store.OIDC, f flow, code string) (id store.Identity, origin store.Origin, allowed bool, err error) {
	ctx := oidc.ClientContext(r.Context(), ssoClient)
	provider, err := s.sso.discovered(ctx, settings.Issuer)
	if err != nil {
		return id, origin, false, err
	}
	token, err := s.oauthConfig(r, provider).Exchange(ctx, code, oauth2.VerifierOption(f.verifier))
	if err != nil {
		return id, origin, false, err
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return id, origin, false, errors.New("the provider sent no ID token")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: settings.ClientID}).Verify(ctx, raw)
	if err != nil {
		return id, origin, false, err
	}
	if idToken.Nonce != f.nonce {
		return id, origin, false, errors.New("nonce in the ID token does not match")
	}

	// Some providers only deliver profile and groups through the userinfo address
	var c claims
	all := map[string]any{}
	read := func(source interface{ Claims(any) error }) error {
		return errors.Join(source.Claims(&all), source.Claims(&c))
	}
	if provider.UserInfoEndpoint() != "" {
		if info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token)); err == nil && info.Subject == idToken.Subject {
			if err := read(info); err != nil {
				return id, origin, false, err
			}
		}
	}
	if err := read(idToken); err != nil {
		return id, origin, false, err
	}

	email, _, _ := strings.Cut(c.Email, "@")
	id = store.Identity{Issuer: idToken.Issuer, Subject: idToken.Subject, Email: c.Email, Name: firstOf(c.Username, c.Name, email),
		Username: c.Username, EmailVerified: fmt.Sprint(c.Verified) == "true"}
	groups := stringList(all[settings.GroupsClaim])
	member := func(of []string) bool {
		return slices.ContainsFunc(of, func(g string) bool { return slices.Contains(groups, g) })
	}
	if len(settings.AdminGroups) > 0 {
		id.Role = "user"
		if member(settings.AdminGroups) {
			id.Role = "admin"
		}
	}
	allowed = len(settings.AllowedGroups) == 0 || member(settings.AllowedGroups) || id.Role == "admin"

	var session struct {
		ID string `json:"sid"`
	}
	if err := idToken.Claims(&session); err != nil {
		return id, origin, false, err
	}
	origin = store.Origin{Issuer: idToken.Issuer, SID: session.ID}
	if settings.Logout {
		origin.IDToken = raw
	}
	return id, origin, allowed, nil
}

func firstOf(options ...string) string {
	for _, option := range options {
		if option != "" {
			return option
		}
	}
	return ""
}

func stringList(value any) (list []string) {
	switch value := value.(type) {
	case string:
		return strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok {
				list = append(list, text)
			}
		}
	}
	return list
}
