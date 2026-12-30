package server

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/scan"
	"newzdex/internal/store"
)

// ───────────── Operation ─────────────

type statusView struct {
	Jobs      []scan.Status `json:"jobs"`
	Playbacks []string      `json:"playbacks"`           // playbacks that are running
	Resting   int           `json:"resting_connections"` // left unused because the provider accepted no more
	Stats     store.Stats   `json:"stats"`
	Groups    []store.Group `json:"groups"`
	Include   []string      `json:"include"` // only what matches these is indexed, empty = everything
}

// statsCache saves the database work: the index page asks every few seconds, while
// counting millions of releases takes about as long.
type statsCache struct {
	mu    sync.Mutex
	until time.Time
	value store.Stats
}

func (c *statsCache) get(s *store.Store) (store.Stats, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	start := time.Now()
	if start.Before(c.until) {
		return c.value, nil
	}
	stats, err := s.Stats()
	if err == nil {
		c.value, c.until = stats, time.Now().Add(20*time.Since(start))
	}
	return stats, err
}

func (s *Server) getStatus(*request) (any, error) {
	stats, err := s.stats.get(s.store)
	if err != nil {
		return nil, err
	}
	groups, err := s.store.Groups()
	return statusView{s.scanner.Status(), s.scanner.Playbacks(), s.scanner.Resting(), stats, groups, s.store.Settings().Filter.Include}, err
}

func (s *Server) startScan(*request) (any, error) { return nil, s.scanner.Start(scan.Live, nil) }

func (s *Server) startJob(r *request) (any, error) {
	limits, err := decodeOptional[scan.Limits](r)
	if err != nil {
		return nil, err
	}
	if limits != nil && (limits.Headers < 0 || limits.Days < 0 || limits.Minutes < 0) {
		return nil, i18n.E("error.negative_limits")
	}
	return nil, s.scanner.Start(r.PathValue("name"), limits)
}

type pauseInput struct {
	Minutes int `json:"minutes"`
}

func (s *Server) pauseJob(r *request) (any, error) {
	input, err := decodeOptional[pauseInput](r)
	if err != nil {
		return nil, err
	}
	duration := time.Duration(0)
	if input != nil {
		duration = time.Duration(min(max(input.Minutes, 0), 525_600)) * time.Minute
	}
	return nil, s.scanner.Pause(r.PathValue("name"), duration)
}

func (s *Server) resumeJob(r *request) (any, error) {
	return nil, s.scanner.Resume(r.PathValue("name"))
}

const usualPlayback = 240 // minutes, in case the end is never reported

// playbackInput fits the templates of common players: those that cannot send true or
// false send the name of the event.
type playbackInput struct {
	Source  string `json:"source"`
	Active  *bool  `json:"active"`
	Event   string `json:"event"` // such as play, PlaybackStart, stop or pause
	Minutes int    `json:"minutes"`
}

func (s *Server) playback(r *request) (any, error) {
	input, err := decode[playbackInput](r)
	if err != nil {
		return nil, err
	}
	if input.Active == nil && input.Event == "" {
		return nil, i18n.E("error.playback")
	}
	if input.Active == nil {
		if input.Active = playing(input.Event); input.Active == nil {
			return nil, nil // has nothing to do with a playback
		}
	}
	if input.Minutes <= 0 {
		input.Minutes = usualPlayback
	}
	s.scanner.Playback(cmp.Or(input.Source, "unnamed"), *input.Active, time.Duration(min(input.Minutes, 1440))*time.Minute)
	return nil, nil
}

// playing interprets the name of an event; the first match decides, because
// "PlaybackStop" also contains "play".
func playing(event string) *bool {
	for _, known := range []struct {
		word   string
		active bool
	}{{"unpause", true}, {"resume", true}, {"stop", false}, {"pause", false}, {"end", false}, {"start", true}, {"play", true}} {
		if strings.Contains(strings.ToLower(event), known.word) {
			return &known.active
		}
	}
	return nil
}

func (s *Server) getSuspects(*request) (any, error) { return s.store.Suspects() }

var rejectParameters = []parameter{
	{"reason", "string", "reason"}, {"limit", "integer", "limit"}, {"offset", "integer", "offset"},
}

type rejectList struct {
	Total   int            `json:"total"`
	Rejects []store.Reject `json:"rejects"`
}

func (s *Server) getRejects(r *request) (any, error) {
	n := numbers{r: r.Request}
	limit, offset := int(min(n.get("limit", 50), maxResults)), int(n.get("offset", 0))
	if n.err != nil {
		return nil, n.err
	}
	total, rejects, err := s.store.Rejects(r.URL.Query().Get("reason"), limit, offset)
	return rejectList{total, rejects}, err
}

func (s *Server) getGroups(*request) (any, error) { return s.store.Groups() }

func (s *Server) addGroup(r *request) (any, error) {
	input, err := decode[store.GroupChoice](r)
	if err != nil {
		return nil, err
	}
	if err := s.store.AddGroup(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) limitGroups(r *request) (any, error) {
	input, err := decode[store.GroupLimits](r)
	if err != nil {
		return nil, err
	}
	if err := s.store.LimitGroups(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) updateGroup(r *request) (any, error) {
	input, err := decode[store.GroupChoice](r)
	if err != nil {
		return nil, err
	}
	input.Name = r.PathValue("name")
	if err := s.store.UpdateGroup(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) deleteGroup(r *request) (any, error) {
	if err := s.store.DeleteGroup(r.PathValue("name")); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

// ───────────── Settings ─────────────

type providerView struct {
	nntp.Config
	HasPassword bool `json:"has_password"`
}

type oidcView struct {
	store.OIDC
	HasSecret      bool   `json:"has_secret"`
	RedirectURL    string `json:"redirect_url"`
	LogoutURL      string `json:"logout_url"` // return address after signing out at the provider
	BackchannelURL string `json:"backchannel_url"`
}

type metadataView struct {
	store.Metadata
	HasTMDBKey bool `json:"has_tmdb_key"`
}

type settingsView struct {
	Provider providerView  `json:"provider"`
	Checker  providerView  `json:"checker"`
	Filter   store.Filter  `json:"filter"`
	General  store.General `json:"general"`
	Jobs     store.Jobs    `json:"jobs"`
	Metadata metadataView  `json:"metadata"`
	OIDC     oidcView      `json:"oidc"`
}

// getSettings never reveals password and secret, only whether they are set.
func (s *Server) getSettings(r *request) (any, error) {
	current := *s.store.Settings()
	view := settingsView{
		Provider: providerView{current.Provider, current.Provider.Password != ""},
		Checker:  providerView{current.Checker, current.Checker.Password != ""},
		Filter:   current.Filter, General: current.General, Jobs: current.Jobs,
		Metadata: metadataView{current.Metadata, current.Metadata.TMDBKey != ""},
		OIDC:     oidcView{current.OIDC, current.OIDC.ClientSecret != "", s.callbackURL(r.Request), s.logoutURL(r.Request), s.backchannelURL(r.Request)},
	}
	view.Provider.Password, view.Checker.Password, view.OIDC.ClientSecret, view.Metadata.TMDBKey = "", "", "", ""
	return view, nil
}

// readAccess fills in a password that was left empty, but not for a different server,
// otherwise the password would go to a foreign address.
func readAccess(r *request, saved nntp.Config) (nntp.Config, error) {
	input, err := decode[nntp.Config](r)
	if input.Password == "" && input.Username != "" && input.Host == saved.Host {
		input.Password = saved.Password
	}
	return input, err
}

func (s *Server) saveChecker(r *request) (any, error) {
	input, err := readAccess(r, s.store.Settings().Checker)
	if err != nil {
		return nil, err
	}
	if err := s.store.SaveChecker(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) removeChecker(*request) (any, error) {
	if err := s.store.RemoveChecker(); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) testChecker(r *request) (any, error) {
	return s.testAccess(r, s.store.Settings().Checker, nntp.CheckLookup)
}

func (s *Server) saveProvider(r *request) (any, error) {
	input, err := readAccess(r, s.store.Settings().Provider)
	if err != nil {
		return nil, err
	}
	if err := s.store.SaveProvider(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) saveJobs(r *request) (any, error) {
	input, err := decode[store.Jobs](r)
	if err != nil {
		return nil, err
	}
	if err := s.store.SaveJobs(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) readMetadata(r *request) (store.Metadata, error) {
	input, err := decode[store.Metadata](r)
	input.TMDBKey = cmp.Or(input.TMDBKey, s.store.Settings().Metadata.TMDBKey)
	return input, err
}

func (s *Server) saveMetadata(r *request) (any, error) {
	input, err := s.readMetadata(r)
	if err != nil {
		return nil, err
	}
	if err := s.store.SaveMetadata(input); err != nil {
		return nil, err
	}
	s.scanner.Restart()
	return nil, nil
}

func (s *Server) testMetadata(r *request) (any, error) {
	input, err := s.readMetadata(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.titles.Test(ctx, input.TMDBKey); err != nil {
		return nil, &failure{http.StatusBadGateway, i18n.From(err)}
	}
	return nil, nil
}

func (s *Server) testProvider(r *request) (any, error) {
	return s.testAccess(r, s.store.Settings().Provider, nntp.Check)
}

func (s *Server) testAccess(r *request, saved nntp.Config, check func(context.Context, nntp.Config) error) (any, error) {
	input, err := readAccess(r, saved)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := check(ctx, input); err != nil {
		return nil, &failure{http.StatusBadGateway, scan.Explain(err)}
	}
	return nil, nil
}

type groupChoices struct {
	Groups []nntp.GroupInfo `json:"groups"`
	Listed bool             `json:"listed"` // false: the server has no list, these are only well-known groups
}

func (s *Server) findGroups(r *request) (any, error) {
	provider := s.store.Settings().Provider
	if provider.Host == "" {
		return nil, fail(http.StatusConflict, "error.provider_first")
	}
	text := strings.Map(func(c rune) rune {
		if strings.ContainsRune("*?[]\\ \t\r\n,!", c) || c > '~' {
			return -1
		}
		return c
	}, r.URL.Query().Get("q"))
	if len(text) < 3 {
		return nil, fail(http.StatusBadRequest, "error.search_length")
	}
	client, err := nntp.Dial(r.Context(), provider)
	if err != nil {
		return nil, &failure{http.StatusBadGateway, scan.Explain(err)}
	}
	defer client.Close()
	groups, unlisted, err := client.FindGroups(text)
	if err != nil {
		return nil, &failure{http.StatusBadGateway, scan.Explain(err)}
	}
	if unlisted != nil {
		log.Printf("The news server provides no list of its groups: %v", unlisted)
	}
	slices.SortFunc(groups, func(a, b nntp.GroupInfo) int { return int(max(-1, min(1, b.Articles-a.Articles))) })
	return groupChoices{groups[:min(len(groups), 100)], unlisted == nil}, nil
}

func (s *Server) saveFilter(r *request) (any, error) {
	input, err := decode[store.Filter](r)
	if err != nil {
		return nil, err
	}
	return nil, s.store.SaveFilter(input)
}

type includeInput struct {
	Include []string `json:"include"`
}

func (s *Server) previewFilter(r *request) (any, error) {
	input, err := decode[includeInput](r)
	if err != nil {
		return nil, err
	}
	return s.store.PreviewInclude(input.Include)
}

func (s *Server) saveGeneral(r *request) (any, error) {
	input, err := decode[store.General](r)
	if err != nil {
		return nil, err
	}
	return nil, s.store.SaveGeneral(input)
}

func (s *Server) readOIDC(r *request) (store.OIDC, error) {
	input, err := decode[store.OIDC](r)
	if saved := s.store.Settings().OIDC; input.ClientSecret == "" && input.Issuer == saved.Issuer {
		input.ClientSecret = saved.ClientSecret
	}
	return input, err
}

func (s *Server) saveOIDC(r *request) (any, error) {
	input, err := s.readOIDC(r)
	if err != nil {
		return nil, err
	}
	provenIssuer := r.user.HasOIDC && input.Issuer == s.store.Settings().OIDC.Issuer
	if input.Enabled && !input.PasswordLogin && !provenIssuer {
		return nil, i18n.E("error.oidc_lockout")
	}
	if err := s.store.SaveOIDC(input); err != nil {
		return nil, err
	}
	s.sso.forget()
	return nil, nil
}

func (s *Server) testOIDC(r *request) (any, error) {
	input, err := s.readOIDC(r)
	if err != nil {
		return nil, err
	}
	provider, err := discover(r.Context(), input.Issuer)
	if err != nil {
		return nil, fail(http.StatusBadGateway, "error.oidc_answer", "problem", err.Error())
	}
	abilities, err := readAbilities(provider)
	return abilities, err
}
