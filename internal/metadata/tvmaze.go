package metadata

import (
	"context"
	"net/url"

	"newzdex/internal/store"
)

// Format: https://www.tvmaze.com/api

type tvmazeShow struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Premiered      string `json:"premiered"`
	Runtime        int    `json:"runtime"`
	AverageRuntime int    `json:"averageRuntime"`
	Externals      struct {
		TVDB int    `json:"thetvdb"`
		IMDb string `json:"imdb"`
	} `json:"externals"`
}

func (s tvmazeShow) title() *store.Title {
	minutes := s.Runtime
	if minutes == 0 {
		minutes = s.AverageRuntime
	}
	return &store.Title{Series: true, Name: s.Name, Year: year(s.Premiered), IMDb: s.Externals.IMDb, TVDB: s.Externals.TVDB, TVmaze: s.ID, Minutes: minutes}
}

func (r *Resolver) tvmazeSearch(ctx context.Context, w wanted) (*store.Title, error) {
	var found []struct{ Show tvmazeShow }
	if err := r.tvmaze.get(ctx, "/search/shows", url.Values{"q": {w.name}}, "", &found); err != nil {
		return nil, err
	}
	for _, result := range found {
		if w.matches(year(result.Show.Premiered), result.Show.Name) {
			return result.Show.title(), nil
		}
	}
	return nil, errNotFound
}

func (r *Resolver) tvmazeByID(ctx context.Context, source, id string) (*store.Title, error) {
	path, query := "/lookup/shows", url.Values{}
	switch source {
	case "tvmaze":
		path = "/shows/" + url.PathEscape(id)
	case "tvdb":
		query.Set("thetvdb", id)
	case "imdb":
		query.Set("imdb", id)
	default:
		return nil, errNotFound
	}
	var show tvmazeShow
	if err := r.tvmaze.get(ctx, path, query, "", &show); err != nil {
		return nil, err
	}
	return show.title(), nil
}
