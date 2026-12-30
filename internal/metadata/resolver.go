package metadata

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"newzdex/internal/parse"
	"newzdex/internal/store"
)

const perRun = 200 // this many titles per run

// Resolver matches releases with films and series.
type Resolver struct {
	store        *store.Store
	tmdb, tvmaze *service
}

func New(s *store.Store) *Resolver {
	return &Resolver{store: s, tmdb: newTMDB(), tvmaze: newTVmaze()}
}

// UseServers replaces the services with other addresses, for example in tests.
func (r *Resolver) UseServers(tmdb, tvmaze string) {
	r.tmdb.address, r.tvmaze.address = tmdb, tvmaze
	r.tmdb.every, r.tvmaze.every = 0, 0
}

// wanted is a title as found in the name of a release.
type wanted struct {
	series bool
	name   string
	year   int
}

// matches requires the same name and at most one year of difference. No match is
// better than a wrong one.
func (w wanted) matches(year int, names ...string) bool {
	if w.year > 0 && year > 0 && (year < w.year-1 || year > w.year+1) {
		return false
	}
	want := store.NameKey(true, w.name, 0)
	return slices.ContainsFunc(names, func(name string) bool { return name != "" && store.NameKey(true, name, 0) == want })
}

// Update looks up what is new in visible releases. It is one of the jobs in
// scan/job.go.
func (r *Resolver) Update(ctx context.Context, progress func(done, total int64)) error {
	pending, err := r.store.PendingTitles(perRun)
	if err != nil {
		return err
	}
	for i, p := range pending {
		progress(int64(i), int64(len(pending)))
		title, err := r.find(ctx, p)
		if errors.Is(err, errNotFound) {
			title, err = nil, nil
		}
		if err != nil {
			return err // the service has a problem, go on next time
		}
		if err := r.store.SaveTitle(p.Key, title); err != nil {
			return err
		}
	}
	return nil
}

func (r *Resolver) find(ctx context.Context, p store.PendingTitle) (*store.Title, error) {
	source, id, _ := strings.Cut(p.Key, ":")
	if source == store.EpisodeSource {
		return r.search(ctx, wanted{name: p.Attributes.FullTitle})
	}
	source, kind, _ := strings.Cut(source, "-")
	series := p.Attributes.Series() || kind == "tv" || source == "tv"
	if source != "movie" && source != "tv" {
		if title, err := r.byID(ctx, source, series, id); !errors.Is(err, errNotFound) {
			return title, err
		}
	}
	w := wanted{series, cmp.Or(p.Attributes.FullTitle, p.Attributes.Title), p.Attributes.Year}
	if w.name == "" {
		return nil, errNotFound
	}
	title, err := r.search(ctx, w)
	for _, name := range parse.WithoutLanguage(w.name) {
		if !errors.Is(err, errNotFound) {
			break
		}
		w.name = name
		title, err = r.search(ctx, w)
	}
	return title, err
}

func (r *Resolver) search(ctx context.Context, w wanted) (*store.Title, error) {
	if key := r.store.Settings().Metadata.TMDBKey; key != "" {
		if title, err := r.tmdbSearch(ctx, key, w); !errors.Is(err, errNotFound) || !w.series {
			return title, err
		}
	}
	if !w.series {
		return nil, errNotFound
	}
	return r.tvmazeSearch(ctx, w)
}

func (r *Resolver) byID(ctx context.Context, source string, series bool, id string) (*store.Title, error) {
	if key := r.store.Settings().Metadata.TMDBKey; key != "" && source != "tvmaze" {
		if title, err := r.tmdbByID(ctx, key, source, series, id); !errors.Is(err, errNotFound) || !series {
			return title, err
		}
	}
	if !series {
		return nil, errNotFound
	}
	return r.tvmazeByID(ctx, source, id)
}

// Keys returns the keys under which releases for an ID are filed. If the ID is still
// unknown, it is looked up right away, so that even the first request from Sonarr or
// Radarr finds something.
func (r *Resolver) Keys(ctx context.Context, source string, series bool, id string) ([]string, error) {
	key := store.IDKey(source, series, id)
	keys, known, err := r.store.TitleKeys(key)
	if err != nil || known || !r.store.Settings().Metadata.Enabled {
		return keys, err
	}
	title, err := r.byID(ctx, source, series, id)
	if errors.Is(err, errNotFound) {
		title, err = nil, nil
	}
	if err != nil {
		return keys, nil // the service has a problem: answer with what is known instead of an error
	}
	if err := r.store.SaveTitle(key, title); err != nil {
		return keys, err
	}
	keys, _, err = r.store.TitleKeys(key)
	return keys, err
}

// Named does the same for a name. That way a search finds a film even if the release
// goes by its German title or by the year of another premiere.
func (r *Resolver) Named(ctx context.Context, series bool, name string, year int) ([]string, error) {
	key := store.NameKey(series, name, year)
	if key == "" {
		return nil, nil
	}
	keys, known, err := r.store.TitleKeys(key)
	if err != nil || known || !r.store.Settings().Metadata.Enabled {
		return keys, err
	}
	title, err := r.find(ctx, store.PendingTitle{Key: key, Attributes: parse.Attributes{Season: -1, Episode: -1, LastEpisode: -1, Title: name, Year: year}})
	if errors.Is(err, errNotFound) {
		title, err = nil, nil
	}
	if err != nil {
		return keys, nil // see Keys
	}
	if err := r.store.SaveTitle(key, title); err != nil {
		return keys, err
	}
	keys, _, err = r.store.TitleKeys(key)
	return keys, err
}

// Test checks the access to the services.
func (r *Resolver) Test(ctx context.Context, key string) error {
	var ignored any
	if err := r.tvmaze.get(ctx, "/search/shows", url.Values{"q": {"test"}}, "", &ignored); err != nil {
		return err
	}
	if key == "" {
		return nil
	}
	return r.tmdb.get(ctx, "/configuration", url.Values{}, key, &ignored)
}
