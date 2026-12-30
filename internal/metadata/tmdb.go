package metadata

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"newzdex/internal/store"
)

// Format: https://developer.themoviedb.org/reference

type tmdbEntry struct {
	ID            int    `json:"id"`
	Title         string `json:"title"` // films
	OriginalTitle string `json:"original_title"`
	ReleaseDate   string `json:"release_date"`
	Name          string `json:"name"` // series
	OriginalName  string `json:"original_name"`
	FirstAirDate  string `json:"first_air_date"`
	ShowID        int    `json:"show_id"` // episodes
}

type tmdbDetails struct {
	tmdbEntry
	IMDb        string `json:"imdb_id"`
	Runtime     int    `json:"runtime"`
	RunTimes    []int  `json:"episode_run_time"`
	ExternalIDs struct {
		IMDb string `json:"imdb_id"`
		TVDB int    `json:"tvdb_id"`
	} `json:"external_ids"`
}

func (r *Resolver) tmdbSearch(ctx context.Context, key string, w wanted) (*store.Title, error) {
	kind, yearField := "movie", "year"
	if w.series {
		kind, yearField = "tv", "first_air_date_year"
	}
	// Compare with German titles first, then with English ones
	attempts := [][2]string{{w.name, "de-DE"}, {w.name, "en-US"}}
	if name := withUmlauts(w.name); name != w.name {
		attempts = append(attempts, [2]string{name, "de-DE"})
	}
	for _, attempt := range attempts {
		query := url.Values{"query": {attempt[0]}, "language": {attempt[1]}}
		if w.year > 0 {
			query.Set(yearField, strconv.Itoa(w.year))
		}
		var found struct{ Results []tmdbEntry }
		if err := r.tmdb.get(ctx, "/search/"+kind, query, key, &found); err != nil {
			return nil, err
		}
		for _, entry := range found.Results {
			if w.matches(year(entry.ReleaseDate+entry.FirstAirDate), entry.Title, entry.OriginalTitle, entry.Name, entry.OriginalName) {
				return r.tmdbDetails(ctx, key, w.series, entry.ID)
			}
		}
	}
	return nil, errNotFound
}

var (
	// In "neue", "Frauen" and "Queen" the letters belong to different sounds
	transcribedRe = regexp.MustCompile(`(^|[^aeq])(ae|oe|ue)`)
	// The same goes for "Duell", "Michael", "Samuel", "Phoenix", "Poesie", "Joe" and "Blue"
	separateRe = regexp.MustCompile(`[dnstx]uell|[hr]aels?$|[mn]uels?$|phoe|poe[st]|oe$|ue$`)
	umlauts    = strings.NewReplacer("ae", "ä", "oe", "ö", "ue", "ü")
)

// withUmlauts turns "Der Koenig der Loewen" into "der könig der löwen". Names of
// releases do without umlauts, but the search does not know that both are the same.
func withUmlauts(name string) string {
	words, changed := strings.Fields(strings.ToLower(name)), false
	for i, word := range words {
		if !separateRe.MatchString(word) && transcribedRe.MatchString(word) {
			words[i], changed = transcribedRe.ReplaceAllStringFunc(word, umlauts.Replace), true
		}
	}
	if !changed {
		return name
	}
	return strings.Join(words, " ")
}

func (r *Resolver) tmdbByID(ctx context.Context, key, source string, series bool, id string) (*store.Title, error) {
	if source == "tmdb" {
		number, _ := strconv.Atoi(id)
		return r.tmdbDetails(ctx, key, series, number)
	}
	var found struct {
		Movies   []tmdbEntry `json:"movie_results"`
		Series   []tmdbEntry `json:"tv_results"`
		Episodes []tmdbEntry `json:"tv_episode_results"`
	}
	if err := r.tmdb.get(ctx, "/find/"+url.PathEscape(id), url.Values{"external_source": {source + "_id"}}, key, &found); err != nil {
		return nil, err
	}
	switch {
	case len(found.Series) > 0:
		return r.tmdbDetails(ctx, key, true, found.Series[0].ID)
	case len(found.Movies) > 0:
		return r.tmdbDetails(ctx, key, false, found.Movies[0].ID)
	case len(found.Episodes) > 0 && found.Episodes[0].ShowID > 0:
		return r.tmdbDetails(ctx, key, true, found.Episodes[0].ShowID)
	}
	return nil, errNotFound
}

func (r *Resolver) tmdbDetails(ctx context.Context, key string, series bool, id int) (*store.Title, error) {
	path, query := "/movie/", url.Values{"language": {"de-DE"}}
	if series {
		path = "/tv/"
		query.Set("append_to_response", "external_ids")
	}
	var d tmdbDetails
	if err := r.tmdb.get(ctx, path+strconv.Itoa(id), query, key, &d); err != nil {
		return nil, err
	}
	t := &store.Title{Series: series, Name: d.Title + d.Name, Year: year(d.ReleaseDate + d.FirstAirDate), IMDb: d.IMDb + d.ExternalIDs.IMDb,
		TVDB: d.ExternalIDs.TVDB, TMDB: d.ID, Minutes: d.Runtime,
		Original: d.OriginalTitle + d.OriginalName}
	if len(d.RunTimes) > 0 {
		t.Minutes = d.RunTimes[0]
	}
	return t, nil
}
