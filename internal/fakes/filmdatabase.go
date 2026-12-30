package fakes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Film is an entry in the simulated film databases.
type Film struct {
	Series   bool
	ID       int // at TMDB; TVmaze knows series as ID+1000
	Name     string
	Original string
	Year     int
	IMDb     string
	TVDB     int
	Minutes  int
}

// FilmDatabase answers like TMDB (at /tmdb) and TVmaze (at /tvmaze).
type FilmDatabase struct {
	*httptest.Server
	Key   string
	Films []Film

	mu       sync.Mutex
	limited  int // this many more requests are turned away with 429
	requests []string
}

func NewFilmDatabase(films ...Film) *FilmDatabase {
	d := &FilmDatabase{Key: "key", Films: films}
	d.Server = httptest.NewServer(http.HandlerFunc(d.serve))
	return d
}

func (d *FilmDatabase) Limit(requests int) {
	d.mu.Lock()
	d.limited = requests
	d.mu.Unlock()
}

// Requests returns the paths of the requests since the last call.
func (d *FilmDatabase) Requests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	list := d.requests
	d.requests = nil
	return list
}

func (d *FilmDatabase) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.requests = append(d.requests, r.URL.Path)
	limited := d.limited > 0
	d.limited--
	d.mu.Unlock()
	if limited {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	path, isTMDB := strings.CutPrefix(r.URL.Path, "/tmdb")
	if isTMDB && r.URL.Query().Get("api_key") != d.Key && r.Header.Get("Authorization") != "Bearer "+d.Key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var answer any
	if isTMDB {
		answer = d.tmdb(path, r)
	} else {
		answer = d.tvmaze(strings.TrimPrefix(path, "/tvmaze"), w, r)
	}
	if answer == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(answer)
}

type object = map[string]any

func (d *FilmDatabase) search(series bool, text string) (found []Film) {
	word, _, _ := strings.Cut(strings.ToLower(text), " ")
	for _, f := range d.Films {
		if f.Series == series && strings.Contains(strings.ToLower(f.Name+" "+f.Original), word) {
			found = append(found, f)
		}
	}
	return found
}

func (d *FilmDatabase) first(match func(Film) bool) *Film {
	if i := slices.IndexFunc(d.Films, match); i >= 0 {
		return &d.Films[i]
	}
	return nil
}

func (d *FilmDatabase) tmdb(path string, r *http.Request) any {
	entry := func(f Film) object {
		date := strconv.Itoa(f.Year) + "-05-01"
		if f.Series {
			return object{"id": f.ID, "name": f.Name, "original_name": f.Original, "first_air_date": date}
		}
		return object{"id": f.ID, "title": f.Name, "original_title": f.Original, "release_date": date}
	}
	kind, id, _ := strings.Cut(strings.Trim(path, "/"), "/")
	switch {
	case kind == "configuration":
		return object{}
	case kind == "search":
		results := []object{}
		for _, f := range d.search(id == "tv", r.URL.Query().Get("query")) {
			results = append(results, entry(f))
		}
		return object{"results": results}
	case kind == "find":
		answer := object{"movie_results": []object{}, "tv_results": []object{}}
		if f := d.first(func(f Film) bool { return f.IMDb == id || strconv.Itoa(f.TVDB) == id }); f != nil {
			answer[map[bool]string{false: "movie_results", true: "tv_results"}[f.Series]] = []object{entry(*f)}
		}
		return answer
	}
	f := d.first(func(f Film) bool { return strconv.Itoa(f.ID) == id && f.Series == (kind == "tv") })
	if f == nil {
		return nil
	}
	details := entry(*f)
	if f.Series {
		details["episode_run_time"], details["external_ids"] = []int{f.Minutes}, object{"imdb_id": f.IMDb, "tvdb_id": f.TVDB}
	} else {
		details["runtime"], details["imdb_id"] = f.Minutes, f.IMDb
	}
	return details
}

func (d *FilmDatabase) tvmaze(path string, w http.ResponseWriter, r *http.Request) any {
	show := func(f Film) object {
		return object{"id": f.ID + 1000, "name": f.Name, "premiered": strconv.Itoa(f.Year) + "-05-01", "averageRuntime": f.Minutes,
			"externals": object{"thetvdb": f.TVDB, "imdb": f.IMDb}}
	}
	query := r.URL.Query()
	switch {
	case path == "/search/shows":
		results := []object{}
		for _, f := range d.search(true, query.Get("q")) {
			results = append(results, object{"score": 1, "show": show(f)})
		}
		return results
	case path == "/lookup/shows":
		f := d.first(func(f Film) bool {
			return f.Series && (f.IMDb == query.Get("imdb") || strconv.Itoa(f.TVDB) == query.Get("thetvdb"))
		})
		if f == nil {
			return nil
		}
		w.Header().Set("Location", "/tvmaze/shows/"+strconv.Itoa(f.ID+1000)) // the original does the same
		w.WriteHeader(http.StatusMovedPermanently)
		return object{}
	}
	f := d.first(func(f Film) bool { return f.Series && path == "/shows/"+strconv.Itoa(f.ID+1000) })
	if f == nil {
		return nil
	}
	return show(*f)
}
