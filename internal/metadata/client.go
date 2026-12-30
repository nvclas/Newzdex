// Package metadata looks up films and series at TMDB and TVmaze. Results are kept in
// the database; only what is missing there or outdated is requested.
package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"newzdex/internal/i18n"
)

var (
	errNotFound = errors.New("nothing found")
	errKey      = i18n.E("error.title_key")
)

// service is a service that may only be asked at intervals.
type service struct {
	name    string
	address string
	every   time.Duration // minimum time between two requests
	http    *http.Client

	mu   sync.Mutex
	next time.Time
}

// TVmaze allows 20 requests in 10 seconds, TMDB about 40 per second. Both limits are
// kept with plenty of room.
func newTVmaze() *service {
	return &service{name: "TVmaze", address: "https://api.tvmaze.com", every: 600 * time.Millisecond, http: &http.Client{Timeout: 15 * time.Second}}
}

func newTMDB() *service {
	return &service{name: "TMDB", address: "https://api.themoviedb.org/3", every: 200 * time.Millisecond, http: &http.Client{Timeout: 15 * time.Second}}
}

// wait keeps the minimum distance, even for simultaneous requests.
func (s *service) wait(ctx context.Context) error {
	s.mu.Lock()
	start := time.Now()
	if s.next.After(start) {
		start = s.next
	}
	s.next = start.Add(s.every)
	s.mu.Unlock()
	select {
	case <-time.After(time.Until(start)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// get loads JSON into target. If the service asks for a break, it gets one.
func (s *service) get(ctx context.Context, path string, query url.Values, key string, target any) error {
	for attempt := 0; ; attempt++ {
		if err := s.wait(ctx); err != nil {
			return err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.address+path+"?"+query.Encode(), nil)
		if err != nil {
			return err
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", "newzdex")
		if strings.Contains(key, ".") { // the newer access token, otherwise the key is part of the address
			request.Header.Set("Authorization", "Bearer "+key)
		} else if key != "" {
			query := request.URL.Query()
			query.Set("api_key", key)
			request.URL.RawQuery = query.Encode()
		}
		response, err := s.http.Do(request)
		if err != nil {
			var failed *url.Error
			if errors.As(err, &failed) {
				err = failed.Err // without the address, it contains the key
			}
			return i18n.E("error.title_service", "service", s.name, "problem", err.Error())
		}
		again, err := s.read(response, target)
		if again == 0 || attempt == 2 {
			return err
		}
		s.mu.Lock()
		s.next = time.Now().Add(again)
		s.mu.Unlock()
	}
}

func (s *service) read(response *http.Response, target any) (again time.Duration, err error) {
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusOK:
		return 0, json.NewDecoder(http.MaxBytesReader(nil, response.Body, 4<<20)).Decode(target)
	case response.StatusCode == http.StatusNotFound:
		return 0, errNotFound
	case response.StatusCode == http.StatusUnauthorized:
		return 0, errKey
	case response.StatusCode == http.StatusTooManyRequests:
		seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		return time.Duration(min(max(seconds, 5), 120)) * time.Second, i18n.E("error.title_pause", "service", s.name)
	}
	return 0, i18n.E("error.title_status", "service", s.name, "status", response.StatusCode)
}

func year(date string) int {
	number, _ := strconv.Atoi(date[:min(4, len(date))])
	return number
}
