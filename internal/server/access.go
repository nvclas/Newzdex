package server

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"newzdex/internal/store"
)

const sessionCookie = "session"

var (
	errSignIn    = fail(http.StatusUnauthorized, "error.sign_in")
	errForbidden = fail(http.StatusForbidden, "error.forbidden")
	errTooMany   = fail(http.StatusTooManyRequests, "error.too_many")
)

// authorize finds out who is asking and whether that is enough for the route.
func (s *Server) authorize(r *request, need access) error {
	if need == forEveryone {
		return nil
	}
	user, manage, err := s.identify(r.Request)
	if err != nil {
		return err
	}
	r.user = user
	if need >= forAccount && !manage || (need == forAdmins || need == forHooks) && !user.Admin() {
		return errForbidden
	}
	return nil
}

// identify recognizes the account by session or API key. manage is false for
// search-only keys.
func (s *Server) identify(r *http.Request) (user store.User, manage bool, err error) {
	if key := apiKey(r); key != "" {
		user, manage, err = s.store.KeyUser(key)
		if err == nil && !s.requests.allow(user.Name, s.store.Settings().General.RequestsPerMinute) {
			return user, false, errTooMany
		}
	} else if cookie, cookieErr := r.Cookie(sessionCookie); cookieErr == nil {
		user, err = s.store.SessionUser(cookie.Value)
		manage = true
	} else {
		return user, false, errSignIn
	}
	if errors.Is(err, store.ErrNotFound) {
		err = errSignIn
	}
	return user, manage, err
}

func apiKey(r *http.Request) string {
	if key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(key)
	}
	if key := r.Header.Get("X-Api-Key"); key != "" {
		return key
	}
	return r.URL.Query().Get("apikey")
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user store.User, origin store.Origin) error {
	token, maxAge, err := s.store.CreateSession(user.ID, origin)
	if err == nil {
		http.SetCookie(w, s.cookie(r, sessionCookie, token, maxAge))
	}
	return err
}

func (s *Server) cookie(r *http.Request, name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.baseURL(r), "https://")}
}

// baseURL is the address at which users reach the indexer.
func (s *Server) baseURL(r *http.Request) string {
	if public := s.store.Settings().General.PublicURL; public != "" {
		return public
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter counts events per key in a fixed time window.
type limiter struct {
	mu     sync.Mutex
	window time.Duration
	reset  time.Time
	counts map[string]int
}

func newLimiter(window time.Duration) *limiter {
	return &limiter{window: window, counts: map[string]int{}}
}

// allow counts along and tells whether the limit is still kept; 0 = no limit.
func (l *limiter) allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.After(l.reset) {
		clear(l.counts)
		l.reset = now.Add(l.window)
	}
	l.counts[key]++
	return limit <= 0 || l.counts[key] <= limit
}
