package store

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/parse"
)

type Filter struct {
	MinCompletion  float64  `json:"min_completion"`
	MinSizeMB      float64  `json:"min_size_mb"`
	Irreparable    bool     `json:"irreparable"` // gaps without recovery data
	Unreadable     bool     `json:"unreadable"`  // random names and garbled characters
	Resolve        bool     `json:"resolve"`     // look for the real name first
	NoPayload      bool     `json:"no_payload"`  // only accompanying files
	Suspicious     bool     `json:"suspicious"`  // disguised programs and bait
	Implausible    bool     `json:"implausible"` // size or picture do not match the name
	Duplicates     bool     `json:"duplicates"`
	CheckContents  bool     `json:"check_contents"` // download samples and look into archives
	HideUnchecked  bool     `json:"hide_unchecked"` // show only after the check
	Password       bool     `json:"password"`
	Broken         bool     `json:"broken"`          // damaged or incomplete on the server
	BlockedPosters []string `json:"blocked_posters"` // parts of poster names
	Include        []string `json:"include"`         // only index what matches one of the lines; empty = everything
	IncludeChanged int64    `json:"include_changed"` // set by the indexer itself
	Exclude        []string `json:"exclude"`         // regex for the subject
	PurgeAfterDays int      `json:"purge_after_days"`
	PurgeAtOnce    bool     `json:"purge_at_once"` // do not wait if nothing can change the verdict any more
}

// resolving tells whether random names are stored and resolved. The real names are
// in the files, so this does not work without samples.
func (f Filter) resolving() bool { return f.Resolve && f.CheckContents }

// Metadata is the lookup in film databases. It sends titles to others and is
// therefore off at first.
type Metadata struct {
	Enabled bool   `json:"enabled"`
	TMDBKey string `json:"tmdb_key,omitempty"` // without a key only series through TVmaze
}

// Pace is the interval of a job and its share of the connections.
type Pace struct {
	Minutes     int `json:"minutes"`     // pause between two runs, 0 = only on demand
	Connections int `json:"connections"` // at most this many, 0 = all
}

// Jobs controls when the jobs run and how much they may use.
type Jobs struct {
	Live     Pace `json:"live"`
	Backfill Pace `json:"backfill"`
	Check    Pace `json:"check"`

	// limits per run of the backfill, 0 = none
	BackfillHeaders    int64 `json:"backfill_headers"`
	BackfillRunDays    int   `json:"backfill_run_days"`
	BackfillRunMinutes int   `json:"backfill_run_minutes"`

	BackfillFrom    string  `json:"backfill_from"`    // time of day "22:00", empty = always
	BackfillUntil   string  `json:"backfill_until"`   //
	BusyConnections int     `json:"busy_connections"` // for backfill and checks during a playback, 0 = pause
	MaxLoad         float64 `json:"max_load"`         // system load per processor core at which both pause, 0 = never
}

type General struct {
	Title             string  `json:"title"`
	PublicURL         string  `json:"public_url"`
	RetentionDays     int     `json:"retention_days"`
	RequestsPerMinute int     `json:"requests_per_minute"`
	MaxIndexGB        float64 `json:"max_index_gb"` // maximum size of the database, 0 = unlimited
}

type OIDC struct {
	Enabled       bool     `json:"enabled"`
	Name          string   `json:"name"`
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ClientSecret  string   `json:"client_secret,omitempty"`
	Scopes        string   `json:"scopes"`
	CreateUsers   bool     `json:"create_users"`
	LinkUsers     bool     `json:"link_users"` // link existing accounts by email or user name, without asking for a password
	GroupsClaim   string   `json:"groups_claim"`
	AllowedGroups []string `json:"allowed_groups"`
	AdminGroups   []string `json:"admin_groups"`
	PasswordLogin bool     `json:"password_login"`
	AutoLogin     bool     `json:"auto_login"` // skip the sign-in page and go straight to the provider

	Logout            bool `json:"logout"`             // signing out applies to the provider as well
	BackchannelLogout bool `json:"backchannel_logout"` // the provider may end sessions
}

type Settings struct {
	Provider nntp.Config
	Checker  nntp.Config // server for the content check, without a host it is the provider
	Filter   Filter
	General  General
	Jobs     Jobs
	Metadata Metadata
	OIDC     OIDC
	exclude  []*regexp.Regexp
	wishes   wishes
}

func defaults() *Settings {
	return &Settings{
		Provider: nntp.Config{Port: 563, TLS: true, Connections: 8},
		Checker:  nntp.Config{Port: 563, TLS: true, Connections: 5},
		Filter: Filter{MinCompletion: 95, Irreparable: true, Unreadable: true, Resolve: true, NoPayload: true, Suspicious: true,
			Implausible: true, Duplicates: true, CheckContents: true, Password: true, Broken: true,
			BlockedPosters: []string{}, Include: []string{}, Exclude: []string{}, PurgeAfterDays: 3},
		General: General{Title: "Newzdex", RequestsPerMinute: 120, MaxIndexGB: 50},
		Jobs:    Jobs{Live: Pace{Minutes: 10}, Backfill: Pace{5, 4}, Check: Pace{5, 2}, BackfillRunMinutes: 30, MaxLoad: 2},
		OIDC: OIDC{Name: "OIDC", Scopes: "openid profile email", CreateUsers: true, GroupsClaim: "groups",
			AllowedGroups: []string{}, AdminGroups: []string{}, PasswordLogin: true},
	}
}

func (c *Settings) sections() map[string]any {
	return map[string]any{"provider": &c.Provider, "checker": &c.Checker, "filter": &c.Filter, "general": &c.General, "jobs": &c.Jobs, "metadata": &c.Metadata, "oidc": &c.OIDC}
}

// Settings returns the current state. The value must not be changed.
func (s *Store) Settings() *Settings { return s.settings.Load() }

func (s *Store) loadSettings() error {
	current := defaults()
	sections := current.sections()
	if err := s.db.each(func(scan func(...any) error) error {
		var name, value string
		if err := scan(&name, &value); err != nil {
			return err
		}
		if target, ok := sections[name]; ok {
			if err := json.Unmarshal([]byte(value), target); err != nil {
				return fmt.Errorf("setting %s is damaged: %w", name, err)
			}
		}
		return nil
	}, "SELECT name, value FROM settings"); err != nil {
		return err
	}
	for _, pattern := range current.Filter.Exclude {
		if re, err := compileExclude(pattern); err == nil {
			current.exclude = append(current.exclude, re)
		}
	}
	current.wishes = parseWishes(current.Filter.Include)
	s.settings.Store(current)
	return nil
}

func checkAccess(p *nntp.Config) error {
	p.Host = strings.TrimSpace(p.Host)
	switch {
	case p.Host == "" || strings.ContainsAny(p.Host, " /\r\n"):
		return i18n.E("error.provider_host")
	case p.Port < 1 || p.Port > 65535:
		return i18n.E("error.provider_port")
	case p.Connections < 1 || p.Connections > 100:
		return i18n.E("error.provider_connections")
	}
	return nil
}

// SaveProvider stores the access to the news server.
func (s *Store) SaveProvider(p nntp.Config) error {
	if err := checkAccess(&p); err != nil {
		return err
	}
	if p.Host == s.Settings().Provider.Host {
		return s.save("provider", p)
	}
	// Article numbers only apply to one server, and so do the cursors
	return s.save("provider", p, "UPDATE groups SET low = 0, high = 0, low_date = 0, exhausted = FALSE, evicted = FALSE, error = '', backfill_error = ''")
}

// SaveChecker stores the access to a separate server for the content check. What the
// server before did not have, the new one may well have.
func (s *Store) SaveChecker(p nntp.Config) error {
	if err := checkAccess(&p); err != nil {
		return err
	}
	if before := s.Settings().Checker; p.Host == before.Host && p.Port == before.Port && p.Username == before.Username {
		return s.save("checker", p)
	}
	return s.save("checker", p, fmt.Sprintf("UPDATE releases SET checked = 0, check_after = 0, check_notes = '', findings = findings & ~%d WHERE findings & %[1]d <> 0", parse.Unavailable))
}

// RemoveChecker has the provider check the contents as well.
func (s *Store) RemoveChecker() error { return s.save("checker", defaults().Checker) }

// SaveFilter stores what counts as junk. This affects the whole index at once.
func (s *Store) SaveFilter(f Filter) error {
	if f.MinCompletion < 0 || f.MinCompletion > 100 {
		return i18n.E("error.completion_range")
	}
	if f.MinSizeMB < 0 || f.PurgeAfterDays < 0 {
		return i18n.E("error.negative_size")
	}
	f.Exclude = trimList(f.Exclude)
	for _, pattern := range f.Exclude {
		if _, err := compileExclude(pattern); err != nil {
			return i18n.E("error.bad_pattern", "pattern", pattern)
		}
	}
	f.BlockedPosters = trimList(f.BlockedPosters)
	widened, err := s.checkInclude(&f)
	if err != nil {
		return err
	}
	var alsoRun []string
	if widened { // what is added now was dropped at the first reading
		alsoRun = append(alsoRun, readAgain)
	}
	if err := s.save("filter", f, alsoRun...); err != nil {
		return err
	}
	return s.markBlocked(f.BlockedPosters)
}

func (s *Store) SaveGeneral(g General) error {
	g.Title = strings.TrimSpace(g.Title)
	g.PublicURL = strings.TrimRight(strings.TrimSpace(g.PublicURL), "/")
	switch {
	case g.Title == "":
		return i18n.E("error.title")
	case g.PublicURL != "" && !isWebURL(g.PublicURL):
		return i18n.E("error.public_url")
	case g.RetentionDays < 0 || g.RequestsPerMinute < 0:
		return i18n.E("error.negative")
	case g.MaxIndexGB != 0 && g.MaxIndexGB < 1:
		return i18n.E("error.index_size")
	}
	if before := s.Settings().General.MaxIndexGB; before > 0 && (g.MaxIndexGB == 0 || g.MaxIndexGB > before) {
		// Now there is room for older posts again. The backfill starts over for them,
		// because only the time tells where exactly the gap begins, not the number
		return s.save("general", g, readAgain+" AND evicted")
	}
	return s.save("general", g)
}

func (s *Store) SaveJobs(j Jobs) error {
	for _, pace := range []Pace{j.Live, j.Backfill, j.Check} {
		if pace.Minutes < 0 || pace.Connections < 0 {
			return i18n.E("error.negative_pace")
		}
	}
	if j.BackfillHeaders < 0 || j.BackfillRunDays < 0 || j.BackfillRunMinutes < 0 || j.BusyConnections < 0 || j.MaxLoad < 0 {
		return i18n.E("error.negative_limits")
	}
	for _, clock := range []string{j.BackfillFrom, j.BackfillUntil} {
		if _, err := time.Parse("15:04", clock); clock != "" && err != nil {
			return i18n.E("error.clock")
		}
	}
	if (j.BackfillFrom == "") != (j.BackfillUntil == "") {
		return i18n.E("error.window")
	}
	return s.save("jobs", j)
}

func (s *Store) SaveMetadata(m Metadata) error {
	m.TMDBKey = strings.TrimSpace(m.TMDBKey)
	return s.save("metadata", m)
}

func (s *Store) SaveOIDC(o OIDC) error {
	o.Issuer, o.ClientID = strings.TrimSpace(o.Issuer), strings.TrimSpace(o.ClientID)
	o.AllowedGroups, o.AdminGroups = trimList(o.AllowedGroups), trimList(o.AdminGroups)
	if o.Enabled && (!isWebURL(o.Issuer) || o.ClientID == "") {
		return i18n.E("error.oidc_incomplete")
	}
	if !o.Enabled {
		o.PasswordLogin = true // otherwise nobody could get in any more
	}
	if !slices.Contains(strings.Fields(o.Scopes), "openid") {
		o.Scopes = strings.TrimSpace("openid " + o.Scopes)
	}
	var alsoRun []string
	if !o.Logout { // then the tokens are no longer needed
		alsoRun = append(alsoRun, "UPDATE sessions SET id_token = '' WHERE id_token <> ''")
	}
	return s.save("oidc", o, alsoRun...)
}

// save writes one section; alsoRun runs in the same transaction.
func (s *Store) save(name string, value any, alsoRun ...string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	err = s.tx(func(tx conn) error {
		for _, statement := range alsoRun {
			if _, err := tx.exec(statement); err != nil {
				return err
			}
		}
		_, err := tx.exec("INSERT INTO settings VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", name, string(raw))
		return err
	})
	if err != nil {
		return err
	}
	return s.loadSettings()
}

func compileExclude(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)" + pattern)
}

func isWebURL(text string) bool {
	u, err := url.Parse(text)
	return err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}

func trimList(list []string) []string {
	result := []string{}
	for _, item := range list {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}
