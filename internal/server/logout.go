package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"newzdex/internal/i18n"
	"newzdex/internal/store"
)

// Signing out through OIDC goes in two directions, both optional: Whoever signs out
// here is sent to the provider and signed out there as well (RP-initiated logout).
// If the provider signs someone out, it says so here (back-channel logout).

const (
	providerPatience = 5 * time.Second  // the provider may hold up signing out here for this long
	logoutTokenAge   = 10 * time.Minute // older messages no longer count
	clockSkew        = 2 * time.Minute
	longestHint      = 6000 // characters, some servers refuse longer addresses
	loggedRefusals   = 20   // per minute, so that nobody can flood the log
)

// abilities is what the provider reveals about signing out.
type abilities struct {
	EndSession  string `json:"-"`
	Logout      bool   `json:"logout"`
	Backchannel bool   `json:"backchannel_logout"`
}

func readAbilities(provider *oidc.Provider) (a abilities, err error) {
	var metadata struct {
		EndSession  string `json:"end_session_endpoint"`
		Backchannel bool   `json:"backchannel_logout_supported"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return a, err
	}
	// The browser goes there, so nothing but a web address is allowed
	if u, err := url.Parse(metadata.EndSession); err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
		a.EndSession, a.Logout = metadata.EndSession, true
	}
	a.Backchannel = metadata.Backchannel
	return a, nil
}

func (s *Server) logoutURL(r *http.Request) string {
	return s.baseURL(r) + "/auth/oidc/logout/callback"
}

func (s *Server) backchannelURL(r *http.Request) string {
	return s.baseURL(r) + "/auth/oidc/logout/backchannel"
}

// providerLogout returns the address for signing out at the provider, or "" if
// signing out here is all there is. At this point the user is already signed out
// here, and a problem at the provider must not change that.
func (s *Server) providerLogout(r *http.Request, origin store.Origin) string {
	settings := s.store.Settings().OIDC
	if !settings.Enabled || !settings.Logout || origin.Issuer == "" || origin.Issuer != settings.Issuer {
		return ""
	}
	type answer struct {
		abilities
		err error
	}
	answers := make(chan answer, 1)
	go func() {
		provider, err := s.sso.discovered(r.Context(), settings.Issuer)
		if err != nil {
			answers <- answer{err: err}
			return
		}
		can, err := readAbilities(provider)
		answers <- answer{can, err}
	}()
	var got answer
	select {
	case got = <-answers:
	case <-time.After(providerPatience):
		got.err = errors.New("the provider does not answer")
	}
	if got.err != nil {
		log.Printf("OIDC: cannot sign out at the provider: %v", got.err)
	}
	if got.EndSession == "" {
		return ""
	}
	target, _ := url.Parse(got.EndSession) // already checked
	query := target.Query()
	query.Set("client_id", settings.ClientID)
	query.Set("post_logout_redirect_uri", s.logoutURL(r))
	if origin.IDToken != "" && len(origin.IDToken) <= longestHint { // without it the provider asks back
		query.Set("id_token_hint", origin.IDToken)
	}
	target.RawQuery = query.Encode()
	return target.String()
}

// finishLogout receives the browser after signing out at the provider.
func (s *Server) finishLogout(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/#/login?signed_out=1", http.StatusFound)
}

// backchannelLogout accepts sign-outs that the provider sends itself. The address is
// public, trust comes from the signature alone.
func (s *Server) backchannelLogout(w http.ResponseWriter, r *http.Request) {
	settings := s.store.Settings().OIDC
	if !settings.Enabled || !settings.BackchannelLogout {
		writeError(w, r, http.StatusNotFound, i18n.T("error.backchannel_off"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	ended, err := s.endByProvider(r, settings, r.PostFormValue("logout_token"))
	if err != nil {
		if s.refusals.allow("", loggedRefusals) {
			log.Printf("OIDC: refused sign-out from the provider: %v", err)
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": i18n.T("error.logout_token").In(language(r))})
		return
	}
	log.Printf("OIDC: sign-out from the provider, sessions ended: %d", ended)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// endByProvider checks a logout token as defined by OpenID Connect Back-Channel
// Logout 1.0 and ends the sessions it refers to. The library checks signature,
// issuer, audience, expiry, event and the ban on a nonce.
func (s *Server) endByProvider(r *http.Request, settings store.OIDC, raw string) (ended int64, err error) {
	if strings.TrimSpace(raw) == "" {
		return 0, errors.New("logout_token is missing")
	}
	provider, err := s.sso.discovered(r.Context(), settings.Issuer)
	if err != nil {
		return 0, err
	}
	token, err := provider.Verifier(&oidc.Config{ClientID: settings.ClientID}).VerifyLogout(r.Context(), raw)
	if err != nil {
		return 0, err
	}
	if age := time.Since(token.IssuedAt); age > logoutTokenAge || age < -clockSkew {
		return 0, fmt.Errorf("token is from %s, the clocks of both machines should agree", token.IssuedAt.Format(time.RFC3339))
	}
	if !s.sso.firstUse(token.TokenID) {
		return 0, errors.New("token has been used before")
	}
	ended, err = s.store.EndOIDCSessions(token.Issuer, token.Subject, token.SessionID)
	if err != nil {
		s.sso.allowAgain(token.TokenID)
	}
	return ended, err
}

// firstUse remembers a token until it is too old anyway.
func (s *sso) firstUse(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for old, used := range s.logouts {
		if now.Sub(used) > logoutTokenAge+clockSkew {
			delete(s.logouts, old)
		}
	}
	if _, used := s.logouts[id]; used {
		return false
	}
	s.logouts[id] = now
	return true
}

func (s *sso) allowAgain(id string) {
	s.mu.Lock()
	delete(s.logouts, id)
	s.mu.Unlock()
}
