// Package server provides the web interface, the JSON API and the Newznab API.
package server

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/metadata"
	"newzdex/internal/scan"
	"newzdex/internal/store"
	"newzdex/web"
)

type Server struct {
	store    *store.Store
	scanner  *scan.Scanner
	titles   *metadata.Resolver
	requests *limiter // requests with an API key, per account
	logins   *limiter // sign-in attempts, per address
	refusals *limiter // log entries about refused logout tokens
	sso      *sso
	stats    statsCache
}

func New(st *store.Store, scanner *scan.Scanner, titles *metadata.Resolver) *Server {
	return &Server{
		store: st, scanner: scanner, titles: titles,
		requests: newLimiter(time.Minute), logins: newLimiter(5 * time.Minute), refusals: newLimiter(time.Minute),
		sso: newSSO(),
	}
}

// Handler connects all addresses with their functions.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range s.routes() {
		mux.HandleFunc(r.method+" /api/v1"+r.path, s.serve(r))
	}
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, i18n.T("error.no_route"))
	})
	mux.HandleFunc("GET /api", s.newznab)
	mux.HandleFunc("GET /api/{$}", s.newznab)
	mux.HandleFunc("GET /auth/oidc/start", s.startSSO)
	mux.HandleFunc("GET /auth/oidc/callback", s.finishSSO)
	mux.HandleFunc("GET /auth/oidc/logout/callback", s.finishLogout)
	mux.HandleFunc("POST /auth/oidc/logout/backchannel", s.backchannelLogout)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := s.store.NeedsSetup(); err != nil {
			http.Error(w, "database cannot be reached", http.StatusServiceUnavailable)
		}
	})
	mux.Handle("/", staticFiles(web.Files))
	return securityHeaders(s.rejectForeignOrigins(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// rejectForeignOrigins protects against requests that a foreign website triggers in
// the browser of a user who is signed in (CSRF).
func (s *Server) rejectForeignOrigins(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protection := http.NewCrossOriginProtection()
		if u, err := url.Parse(s.store.Settings().General.PublicURL); err == nil && u.Host != "" {
			protection.AddTrustedOrigin(u.Scheme + "://" + u.Host)
		}
		protection.Handler(next).ServeHTTP(w, r)
	})
}

// failure is an error whose text and status go to the caller.
type failure struct {
	status  int
	message i18n.Message
}

func (f *failure) Error() string { return f.message.In(i18n.Fallback) }

func fail(status int, key string, args ...any) error { return &failure{status, i18n.T(key, args...)} }

// describe translates an error into status and text. Anything unexpected is only
// logged, not passed on.
func describe(err error) (status int, message i18n.Message) {
	var known *failure
	var input *i18n.Error
	switch {
	case errors.As(err, &known):
		return known.status, known.message
	case errors.As(err, &input):
		return http.StatusBadRequest, input.Message
	case errors.Is(err, scan.ErrRunning):
		return http.StatusConflict, i18n.T("error.job_running")
	case errors.Is(err, store.ErrNotFound), errors.Is(err, scan.ErrUnknownJob):
		return http.StatusNotFound, i18n.T("error.not_found")
	}
	log.Printf("Error: %v", err)
	return http.StatusInternalServerError, i18n.T("error.internal")
}
