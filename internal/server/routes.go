package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
	"newzdex/internal/scan"
	"newzdex/internal/store"
)

// access determines who may use a route.
type access int

const (
	forEveryone access = iota
	forSearch          // every account, even with a search-only key
	forHooks           // administrators, even with a search-only key, which can safely be given to a player
	forAccount         // the account itself, with a session or a key with management rights
	forAdmins
)

// route describes an address of the JSON API. The OpenAPI description is made from
// the same list, so it cannot get outdated.
type route struct {
	method, path string
	access       access
	group        string // api.tag.… in the language files, which also have the summary as api.<method> <path>
	query        []parameter
	body         any
	handle       func(*request) (any, error)
}

type parameter struct{ name, kind, about string } // about is found as api.param.… in the language files

func (s *Server) routes() []route {
	return []route{
		{"GET", "/session", forEveryone, "sign_in", nil, nil, s.getSession},
		{"POST", "/setup", forEveryone, "sign_in", nil, credentials{}, s.setup},
		{"POST", "/login", forEveryone, "sign_in", nil, credentials{}, s.login},
		{"POST", "/logout", forEveryone, "sign_in", nil, nil, s.logout},

		{"GET", "/releases", forSearch, "search", searchParameters, nil, s.searchReleases},
		{"GET", "/releases/{guid}", forSearch, "search", nil, nil, s.getRelease},
		{"GET", "/releases/{guid}/nzb", forSearch, "search", nil, nil, s.getNZB},
		{"PUT", "/releases/{guid}/approval", forAdmins, "search", nil, approval{}, s.approveRelease},
		{"POST", "/releases/{guid}/check", forAdmins, "search", nil, nil, s.recheckRelease},
		{"DELETE", "/releases/{guid}", forAdmins, "search", nil, nil, s.deleteRelease},
		{"GET", "/categories", forSearch, "search", nil, nil, s.getCategories},
		{"GET", "/filters", forSearch, "search", nil, nil, s.getFilters},

		{"GET", "/account", forAccount, "account", nil, nil, s.getAccount},
		{"PUT", "/account/password", forAccount, "account", nil, passwordChange{}, s.changePassword},
		{"DELETE", "/account/oidc", forAccount, "account", nil, nil, s.unlinkSSO},
		{"GET", "/account/keys", forAccount, "account", nil, nil, s.getKeys},
		{"POST", "/account/keys", forAccount, "account", nil, newKey{}, s.createKey},
		{"DELETE", "/account/keys/{id}", forAccount, "account", nil, nil, s.deleteKey},

		{"GET", "/status", forAdmins, "operation", nil, nil, s.getStatus},
		{"POST", "/scan", forAdmins, "operation", nil, nil, s.startScan},
		{"POST", "/jobs/{name}/start", forAdmins, "operation", nil, scan.Limits{}, s.startJob},
		{"POST", "/jobs/{name}/pause", forAdmins, "operation", nil, pauseInput{}, s.pauseJob},
		{"POST", "/jobs/{name}/resume", forAdmins, "operation", nil, nil, s.resumeJob},
		{"POST", "/playback", forHooks, "operation", nil, playbackInput{}, s.playback},
		{"GET", "/posters", forAdmins, "operation", nil, nil, s.getSuspects},
		{"GET", "/rejects", forAdmins, "operation", rejectParameters, nil, s.getRejects},
		{"GET", "/groups", forAdmins, "operation", nil, nil, s.getGroups},
		{"POST", "/groups", forAdmins, "operation", nil, store.GroupChoice{}, s.addGroup},
		{"PUT", "/groups", forAdmins, "operation", nil, store.GroupLimits{}, s.limitGroups},
		{"PUT", "/groups/{name}", forAdmins, "operation", nil, store.GroupChoice{}, s.updateGroup},
		{"DELETE", "/groups/{name}", forAdmins, "operation", nil, nil, s.deleteGroup},

		{"GET", "/settings", forAdmins, "settings", nil, nil, s.getSettings},
		{"PUT", "/settings/provider", forAdmins, "settings", nil, nntp.Config{}, s.saveProvider},
		{"POST", "/settings/provider/test", forAdmins, "settings", nil, nntp.Config{}, s.testProvider},
		{"PUT", "/settings/checker", forAdmins, "settings", nil, nntp.Config{}, s.saveChecker},
		{"DELETE", "/settings/checker", forAdmins, "settings", nil, nil, s.removeChecker},
		{"POST", "/settings/checker/test", forAdmins, "settings", nil, nntp.Config{}, s.testChecker},
		{"GET", "/settings/provider/groups", forAdmins, "settings",
			[]parameter{{"q", "string", "group_name"}}, nil, s.findGroups},
		{"PUT", "/settings/filter", forAdmins, "settings", nil, store.Filter{}, s.saveFilter},
		{"POST", "/settings/filter/preview", forAdmins, "settings", nil, includeInput{}, s.previewFilter},
		{"PUT", "/settings/general", forAdmins, "settings", nil, store.General{}, s.saveGeneral},
		{"PUT", "/settings/jobs", forAdmins, "settings", nil, store.Jobs{}, s.saveJobs},
		{"PUT", "/settings/metadata", forAdmins, "settings", nil, store.Metadata{}, s.saveMetadata},
		{"POST", "/settings/metadata/test", forAdmins, "settings", nil, store.Metadata{}, s.testMetadata},
		{"PUT", "/settings/oidc", forAdmins, "settings", nil, store.OIDC{}, s.saveOIDC},
		{"POST", "/settings/oidc/test", forAdmins, "settings", nil, store.OIDC{}, s.testOIDC},

		{"GET", "/users", forAdmins, "users", nil, nil, s.getUsers},
		{"POST", "/users", forAdmins, "users", nil, store.NewUser{}, s.createUser},
		{"PUT", "/users/{id}", forAdmins, "users", nil, userInput{}, s.updateUser},
		{"PUT", "/users/{id}/password", forAdmins, "users", nil, passwordChange{}, s.setPassword},
		{"DELETE", "/users/{id}", forAdmins, "users", nil, nil, s.deleteUser},

		{"GET", "/openapi.json", forEveryone, "description", nil, nil, s.getOpenAPI},
	}
}

// request bundles what a route has to know about the call.
type request struct {
	*http.Request
	w    http.ResponseWriter
	user store.User
}

// file is a result that is delivered as a file instead of JSON.
type file func(http.ResponseWriter) error

func (s *Server) serve(route route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := &request{Request: r, w: w}
		result, err := any(nil), s.authorize(req, route.access)
		if err == nil {
			result, err = route.handle(req)
		}
		if err != nil {
			status, message := describe(err)
			writeError(w, r, status, message)
			return
		}
		i18n.Localize(result, language(r))
		switch result := result.(type) {
		case nil:
			w.WriteHeader(http.StatusNoContent)
		case file:
			if err := result(w); err != nil {
				describe(err)
			}
		default:
			writeJSON(w, http.StatusOK, result)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.Encode(value)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, message i18n.Message) {
	writeJSON(w, status, map[string]string{"error": message.In(language(r))})
}

// language is the language in which someone wants to read answers.
func language(r *http.Request) string { return i18n.Choose(r.Header.Get("Accept-Language")) }

// decode reads the JSON body of the request and rejects unknown fields.
func decode[T any](r *request) (value T, err error) {
	decoder := json.NewDecoder(http.MaxBytesReader(r.w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		if errors.Is(err, io.EOF) {
			return value, fail(http.StatusBadRequest, "error.no_data")
		}
		return value, fail(http.StatusBadRequest, "error.bad_json", "problem", err.Error())
	}
	return value, nil
}

// decodeOptional is decode for requests that are valid without a body as well.
func decodeOptional[T any](r *request) (value *T, err error) {
	if r.ContentLength == 0 {
		return nil, nil
	}
	result, err := decode[T](r)
	return &result, err
}

func (r *request) id() (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// numbers reads integer parameters and remembers the first error.
type numbers struct {
	r   *http.Request
	err error
}

func (n *numbers) get(name string, fallback int64) int64 {
	text := n.r.URL.Query().Get(name)
	if text == "" {
		return fallback
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 {
		if n.err == nil {
			n.err = fail(http.StatusBadRequest, "error.bad_number", "name", name)
		}
		return fallback
	}
	return value
}
