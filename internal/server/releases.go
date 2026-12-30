package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"newzdex/internal/i18n"
	"newzdex/internal/parse"
	"newzdex/internal/scan"
	"newzdex/internal/store"
)

const maxResults = 100

var searchParameters = []parameter{
	{"q", "string", "terms"}, {"category", "string", "category"},
	{"language", "string", "language"}, {"resolution", "string", "resolution"}, {"source", "string", "source"},
	{"codec", "string", "codec"}, {"hdr", "string", "hdr"}, {"audio", "string", "audio"},
	{"release_group", "string", "release_group"}, {"group", "string", "newsgroup"},
	{"max_age", "integer", "max_age"}, {"min_size", "integer", "min_size"}, {"max_size", "integer", "max_size"},
	{"sort", "string", "sort"}, {"order", "string", "order"}, {"limit", "integer", "limit"}, {"offset", "integer", "offset"},
	{"junk", "boolean", "junk"},
}

type releaseList struct {
	Total    int             `json:"total"`
	Offset   int             `json:"offset"`
	Releases []store.Release `json:"releases"`
}

func (s *Server) searchReleases(r *request) (any, error) {
	params := r.URL.Query()
	n := numbers{r: r.Request}
	query := store.Query{
		Text: params.Get("q"), Group: params.Get("group"), MaxAgeDays: n.get("max_age", 0),
		MinSize: n.get("min_size", 0), MaxSize: n.get("max_size", 0),
		Sort: params.Get("sort"), Ascending: params.Get("order") == "asc", Junk: params.Get("junk") == "true",
		Limit: int(min(n.get("limit", 50), maxResults)), Offset: int(n.get("offset", 0)),
	}
	if n.err != nil {
		return nil, n.err
	}
	if query.Sort != "" && !store.ValidSort(query.Sort) {
		return nil, fail(http.StatusBadRequest, "error.bad_sort")
	}
	if query.Junk && !r.user.Admin() {
		return nil, errForbidden
	}
	var err error
	if query.Tags, err = parseTags(params); err != nil {
		return nil, err
	}
	if query.Categories, err = parseCategories(params.Get("category")); err != nil {
		return nil, err
	}
	total, releases, err := s.store.Search(query)
	return releaseList{total, query.Offset, releases}, err
}

func parseCategories(list string) (categories []int, err error) {
	for _, text := range strings.Split(list, ",") {
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		number, err := strconv.Atoi(text)
		if err != nil {
			return nil, fail(http.StatusBadRequest, "error.bad_category", "value", text)
		}
		categories = append(categories, number)
	}
	return categories, nil
}

// parseTags reads the attributes to filter by.
func parseTags(params url.Values) (choices [][]string, err error) {
	for _, name := range parse.TagNames {
		var tags []string
		for _, text := range strings.Split(params.Get(name), ",") {
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			tag := parse.Tag(name, text)
			if tag == "" {
				return nil, fail(http.StatusBadRequest, "error.bad_filter", "name", name, "value", text)
			}
			tags = append(tags, tag)
		}
		if tags != nil {
			choices = append(choices, tags)
		}
	}
	return choices, nil
}

type filterChoices struct {
	Facets     []parse.Facet `json:"facets"`
	Newsgroups []string      `json:"newsgroups"`
}

func (s *Server) getFilters(*request) (any, error) {
	groups, err := s.store.Groups()
	names := make([]string, len(groups))
	for i, group := range groups {
		names[i] = group.Name
	}
	return filterChoices{parse.Facets, names}, err
}

type releaseDetails struct {
	store.Release
	FileList     []store.File    `json:"file_list"`
	NFO          string          `json:"nfo"`
	Alternatives []store.Release `json:"alternatives"` // other uploads with the same name
}

// visible tells whether an account may see and download a release. Filtered releases
// are for administrators. Only duplicates are open to everyone, in case the upload
// on display fails to download.
func visible(user store.User, release store.Release) bool {
	return user.Admin() || !slices.ContainsFunc(release.Junk, func(reason store.Reason) bool { return reason.Name != "duplicate" })
}

// release returns a release if this account may see it.
func (s *Server) release(user store.User, guid string) (store.Release, error) {
	release, err := s.store.Release(guid)
	if err == nil && !visible(user, release) {
		return store.Release{}, store.ErrNotFound
	}
	return release, err
}

func (s *Server) getRelease(r *request) (any, error) {
	release, err := s.release(r.user, r.PathValue("guid"))
	if err != nil {
		return nil, err
	}
	details := releaseDetails{Release: release}
	if details.FileList, err = s.store.Files(release.ID); err != nil {
		return nil, err
	}
	if details.NFO, err = s.store.NFO(release.ID); err != nil {
		return nil, err
	}
	details.Alternatives, err = s.store.Alternatives(release)
	details.Alternatives = slices.DeleteFunc(details.Alternatives, func(other store.Release) bool { return !visible(r.user, other) })
	return details, err
}

type approval struct {
	Approved bool `json:"approved"`
}

func (s *Server) approveRelease(r *request) (any, error) {
	input, err := decode[approval](r)
	if err != nil {
		return nil, err
	}
	return nil, s.store.Approve(r.PathValue("guid"), input.Approved)
}

func (s *Server) recheckRelease(r *request) (any, error) {
	if err := s.store.RequestCheck(r.PathValue("guid")); err != nil {
		return nil, err
	}
	if err := s.scanner.Start(scan.Check, nil); err != nil && !errors.Is(err, scan.ErrRunning) {
		return nil, err // if the check is running already, the release is included right away
	}
	return nil, nil
}

func (s *Server) deleteRelease(r *request) (any, error) {
	return nil, s.store.DeleteRelease(r.PathValue("guid"))
}

func (s *Server) getNZB(r *request) (any, error) {
	release, err := s.release(r.user, r.PathValue("guid"))
	if err != nil {
		return nil, err
	}
	return s.nzbFile(release), nil
}

var unsafeInFilename = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)

func (s *Server) nzbFile(release store.Release) file {
	return func(w http.ResponseWriter) error {
		name := []rune(unsafeInFilename.ReplaceAllString(release.Name, "_"))
		full := string(name[:min(len(name), 180)]) + ".nzb"
		ascii := strings.Map(func(r rune) rune {
			if r > '~' {
				return '_'
			}
			return r
		}, full)
		w.Header().Set("Content-Type", "application/x-nzb")
		w.Header().Set("Content-Disposition",
			fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, url.PathEscape(full)))
		return s.store.WriteNZB(w, release)
	}
}

type category struct {
	ID       int        `json:"id"`
	Name     i18n.Text  `json:"name"`
	Children []category `json:"children,omitempty"`
}

func (s *Server) getCategories(*request) (any, error) { return categories(parse.Categories), nil }

func categories(list []parse.Category) (named []category) {
	for _, c := range list {
		name := i18n.T("category." + strconv.Itoa(c.ID))
		named = append(named, category{c.ID, i18n.Text{Message: name}, categories(c.Children)})
	}
	return named
}
