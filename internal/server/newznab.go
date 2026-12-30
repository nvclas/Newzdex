package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"newzdex/internal/parse"
	"newzdex/internal/store"
)

// Newznab is the common language of SABnzbd, Prowlarr, NZBHydra and others. Errors
// come with status 200 and an <error> element there.

type newznabError struct {
	code int
	text string
}

func (e newznabError) Error() string { return e.text }

var functions = map[string]string{
	"caps": "caps", "c": "caps",
	"search": "search", "s": "search", "tvsearch": "tvsearch", "tv-search": "tvsearch", "tv": "tvsearch",
	"movie": "movie", "movie-search": "movie", "music": "music", "audio": "music", "audio-search": "music",
	"book": "book", "book-search": "book",
	"get": "get", "g": "get", "details": "details", "d": "details",
	"getnfo": "getnfo", "info": "getnfo", "i": "getnfo",
	"register": "unavailable", "comments": "unavailable", "user": "unavailable",
	"cartadd": "unavailable", "cartdel": "unavailable",
}

// idParameters connects the search by ID with the sources in store.IDKey. None of
// the databases knows rid (TVRage, discontinued) and traktid.
var idParameters = []struct{ name, source string }{
	{"tvdbid", "tvdb"}, {"tvmazeid", "tvmaze"}, {"tmdbid", "tmdb"}, {"imdbid", "imdb"}, {"rid", ""}, {"traktid", ""},
}

func (s *Server) newznab(w http.ResponseWriter, r *http.Request) {
	if err := s.answerNewznab(w, r); err != nil {
		var known newznabError
		if !errors.As(err, &known) {
			_, message := describe(err)
			known = newznabError{900, message.In(language(r))}
		}
		s.writeNewznab(w, r, errorXML{Code: known.code, Description: known.text}, "error")
	}
}

func (s *Server) answerNewznab(w http.ResponseWriter, r *http.Request) error {
	params := r.URL.Query()
	name := params.Get("t")
	if name == "" {
		return newznabError{200, "Missing parameter (t)"}
	}
	function := functions[name]
	if function == "caps" {
		s.writeNewznab(w, r, s.capabilities(), "caps")
		return nil
	}
	user, _, err := s.identify(r)
	if errors.Is(err, errTooMany) {
		return newznabError{500, "Request limit reached"}
	} else if errors.Is(err, errSignIn) {
		return newznabError{100, "Incorrect user credentials"}
	} else if err != nil {
		return err
	}

	switch function {
	case "":
		return newznabError{202, "No such function"}
	case "unavailable":
		return newznabError{203, "Function not available"}
	case "get", "details", "getnfo":
		guid := firstOf(params.Get("id"), params.Get("guid"))
		if guid == "" {
			return newznabError{200, "Missing parameter (id)"}
		}
		release, err := s.release(user, guid[strings.LastIndexByte(guid, '/')+1:])
		if errors.Is(err, store.ErrNotFound) {
			return newznabError{300, "No such item"}
		} else if err != nil {
			return err
		}
		switch function {
		case "get":
			return s.nzbFile(release)(w)
		case "getnfo":
			return s.writeNFO(w, r, release)
		}
		s.writeNewznab(w, r, s.feed(r, 1, 0, []store.Release{release}), "rss")
		return nil
	}

	query, err := s.newznabQuery(r, function)
	if errors.Is(err, errUnknownTitle) {
		s.writeNewznab(w, r, s.feed(r, 0, 0, nil), "rss")
		return nil
	} else if err != nil {
		return err
	}
	total, releases, err := s.store.Search(query)
	if err == nil && total == 0 && len(query.Titles) > 0 && query.Text != "" && !numberRe.MatchString(query.Text) {
		query.Titles = nil // nothing is known under the ID, the name may still match
		total, releases, err = s.store.Search(query)
	}
	if err != nil {
		return err
	}
	s.writeNewznab(w, r, s.feed(r, total, query.Offset, releases), "rss")
	return nil
}

// writeNFO returns the NFO file, with raw=1 as plain text.
func (s *Server) writeNFO(w http.ResponseWriter, r *http.Request, release store.Release) error {
	text, err := s.store.NFO(release.ID)
	if err != nil {
		return err
	}
	if text == "" {
		return newznabError{300, "No such item"}
	}
	if r.URL.Query().Get("raw") == "1" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, err := io.WriteString(w, text)
		return err
	}
	feed := s.feed(r, 1, 0, []store.Release{release})
	feed.Channel.Items[0].Description = text
	s.writeNewznab(w, r, feed, "rss")
	return nil
}

func (s *Server) newznabQuery(r *http.Request, function string) (q store.Query, err error) {
	params := r.URL.Query()
	var terms []string
	for _, name := range []string{"q", "artist", "album", "author", "title"} {
		if text := params.Get(name); text != "" {
			terms = append(terms, text)
		}
	}
	titles, asked, err := s.titleKeys(r, function == "tvsearch")
	if err != nil {
		return q, err
	}
	text := strings.Join(terms, " ")
	number := numberRe.FindStringSubmatch(text) // Sonarr asks for anime with the ID and the number of the episode
	if asked && len(titles) == 0 && (text == "" || number != nil) {
		if titles == nil {
			return q, newznabError{201, "Incorrect parameter (this ID type is not supported, use q)"}
		}
		return q, errUnknownTitle
	}
	n := numbers{r: r}
	q = store.Query{
		Titles: titles,
		Text:   text, Group: params.Get("group"), MaxAgeDays: n.get("maxage", 0),
		MinSize: n.get("minsize", 0), MaxSize: n.get("maxsize", 0),
		Limit: int(min(n.get("limit", 50), maxResults)), Offset: int(n.get("offset", 0)),
	}
	if function == "tvsearch" {
		if err := readEpisode(&q, params.Get("season"), params.Get("ep")); err != nil {
			return q, err
		}
	}
	if asked && number != nil {
		episode, _ := strconv.Atoi(number[1])
		q.Named = store.Named{Titles: titles, Episode: &episode}
	}
	if text := params.Get("q"); text != "" && !asked && function != "music" && function != "book" {
		if q.Named, err = s.named(r, function, text); err != nil {
			return q, err
		}
	}
	if q.Categories, err = parseCategories(params.Get("cat")); err != nil || n.err != nil {
		return q, newznabError{201, "Incorrect parameter"}
	}
	return q, nil
}

// titleKeys translates an ID into the keys under which releases are filed. asked is
// true if the request contained an ID at all. The keys are nil if none of the IDs can
// be looked up, and empty if there is no such title.
func (s *Server) titleKeys(r *http.Request, series bool) (keys []string, asked bool, err error) {
	for _, parameter := range idParameters {
		id := r.URL.Query().Get(parameter.name)
		if id == "" || id == "0" {
			continue
		}
		asked = true
		if parameter.source == "" {
			continue
		}
		number, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(id), "tt"))
		if err != nil || number <= 0 {
			return nil, true, newznabError{201, "Incorrect parameter (" + parameter.name + ")"}
		}
		if id = strconv.Itoa(number); parameter.source == "imdb" { // sometimes with, sometimes without "tt" and zeros
			id = fmt.Sprintf("tt%07d", number)
		}
		found, err := s.titles.Keys(r.Context(), parameter.source, series, id)
		if err != nil {
			return nil, true, err
		}
		if keys = append(keys, found...); keys == nil && s.store.Settings().Metadata.Enabled {
			keys = []string{}
		}
	}
	return keys, asked, nil
}

var errUnknownTitle = errors.New("no title is known under this ID")

var (
	filmRe    = regexp.MustCompile(`^(.*\S)[ .(]+((?:19|20)\d{2})\)?$`)
	numberRe  = regexp.MustCompile(`^[Ee]?(\d{1,4})$`)
	countedRe = regexp.MustCompile(`(?i)^(.*[^\s.])[ .]+E?(\d{2,4})$`)
)

// named recognizes the film or episode in a search text like "Kingsman 2015",
// "Tatort S01E02" or, for anime, "Naruto 446". Without the year, a film would be
// ambiguous.
func (s *Server) named(r *http.Request, function, text string) (n store.Named, err error) {
	if a := parse.Describe(text); a.Season >= 0 && a.Title != "" {
		if n.Season = &a.Season; a.Episode >= 0 {
			n.Episode = &a.Episode
		}
		n.Titles, err = s.titles.Named(r.Context(), true, a.Title, 0)
		return n, err
	}
	if function == "tvsearch" {
		n.Titles, err = s.titles.Named(r.Context(), true, text, 0)
		return n, err
	}
	name, year := text, r.URL.Query().Get("year")
	if film := filmRe.FindStringSubmatch(text); film != nil {
		name, year = film[1], film[2]
	} else if counted := countedRe.FindStringSubmatch(text); counted != nil && function == "search" {
		number, _ := strconv.Atoi(counted[2])
		n.Episode = &number
		n.Titles, err = s.titles.Named(r.Context(), true, counted[1], 0)
		return n, err
	}
	if number, _ := strconv.Atoi(year); number > 0 {
		n.Titles, err = s.titles.Named(r.Context(), false, name, number)
	}
	return n, err
}

// readEpisode understands season=1&ep=3, S01/E03 and, for daily shows,
// season=2026&ep=12/27.
func readEpisode(q *store.Query, season, episode string) error {
	if season == "" {
		return nil
	}
	number, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(season), "S"))
	if err != nil {
		return newznabError{201, "Incorrect parameter (season)"}
	}
	if number >= 1000 {
		q.AirDate = season
		if month, day, ok := strings.Cut(episode, "/"); ok {
			q.AirDate = fmt.Sprintf("%s-%02s-%02s", season, month, day)
		}
		return nil
	}
	q.Season = &number
	if episode == "" {
		return nil
	}
	e, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(episode), "E"))
	if err != nil {
		return newznabError{201, "Incorrect parameter (ep)"}
	}
	q.Episode = &e
	return nil
}

func (s *Server) capabilities() capsXML {
	settings := s.store.Settings()
	general := settings.General
	caps := capsXML{
		Server:       serverXML{"1.0", general.Title},
		Limits:       limitsXML{maxResults, 50},
		Retention:    retentionXML{general.RetentionDays},
		Registration: registrationXML{"no", "no"},
		Searching: searchingXML{
			Search: searchXML{"yes", "q"}, TV: searchXML{"yes", "q,season,ep"}, Movie: searchXML{"yes", "q"},
			Audio: searchXML{"yes", "q,artist,album"}, Book: searchXML{"yes", "q,author,title"},
		},
	}
	if settings.Metadata.Enabled { // otherwise Sonarr and Radarr would hardly find anything by ID
		caps.Searching.TV.Params += ",tvdbid,tvmazeid,imdbid,tmdbid"
		if settings.Metadata.TMDBKey != "" { // only TMDB knows films
			caps.Searching.Movie.Params += ",imdbid,tmdbid"
		}
	}
	for _, category := range parse.Categories {
		entry := categoryXML{ID: category.ID, Name: category.Name}
		for _, child := range category.Children {
			entry.Children = append(entry.Children, subcategoryXML{child.ID, child.Name})
		}
		caps.Categories.List = append(caps.Categories.List, entry)
	}
	return caps
}

func (s *Server) feed(r *http.Request, total, offset int, releases []store.Release) rssXML {
	base, key := s.baseURL(r), apiKey(r)
	rss := rssXML{Version: "2.0", Namespace: "http://www.newznab.com/DTD/2010/feeds/attributes/",
		Channel: channelXML{Title: s.store.Settings().General.Title, Description: "Newznab-API", Link: base + "/",
			Response: responseXML{offset, total}, Items: []itemXML{}}}
	for _, release := range releases {
		download := base + "/api?" + url.Values{"t": {"get"}, "id": {release.GUID}, "apikey": {key}}.Encode()
		page := base + "/#/release/" + release.GUID
		date := time.Unix(release.Posted, 0).UTC().Format(time.RFC1123Z)
		item := itemXML{Title: release.Name, GUID: guidXML{true, page}, Link: download, Comments: page, Date: date,
			Category: parse.CategoryName(release.Category), Description: release.Name,
			Enclosure: enclosureXML{download, release.Size, "application/x-nzb"}}
		add := func(name string, value any) {
			item.Attributes = append(item.Attributes, attributeXML{name, fmt.Sprint(value)})
		}
		add("category", release.Category/1000*1000)
		if release.Category%1000 != 0 {
			add("category", release.Category)
		}
		add("size", release.Size)
		add("files", release.Files)
		add("poster", release.Poster)
		add("guid", release.GUID)
		add("usenetdate", date)
		add("completion", int(release.Completion))
		if release.Password {
			add("password", 1)
		} else if release.Checked > 0 {
			add("password", 0)
		}
		for _, group := range release.Groups {
			add("group", group)
		}
		addDetails(add, release)
		rss.Channel.Items = append(rss.Channel.Items, item)
	}
	return rss
}

// addDetails adds the attributes under the names that Newznab has for them.
func addDetails(add func(string, any), release store.Release) {
	a := release.Attributes
	text := func(name, value string) {
		if value != "" {
			add(name, value)
		}
	}
	number := func(name string, value int) {
		if value > 0 {
			add(name, value)
		}
	}
	text("team", a.Group)
	text("resolution", a.Resolution)
	text("video", strings.TrimSpace(a.Codec+" "+a.HDR))
	text("audio", strings.TrimSpace(a.Audio+" "+a.Channels))
	for _, code := range a.Languages {
		text("language", parse.LanguageName(code))
	}
	if a.Season >= 0 {
		add("season", a.Season)
	}
	if a.Episode >= 0 {
		add("episode", a.Episode)
	}
	text("tvairdate", a.AirDate)
	number("year", a.Year)
	if t := release.Title; t != nil {
		text("imdb", strings.TrimPrefix(t.IMDb, "tt"))
		number("tvdbid", t.TVDB)
		number("tvmazeid", t.TVmaze)
		number("tmdbid", t.TMDB)
		if t.Series {
			text("tvtitle", t.Name)
		} else {
			text("imdbtitle", t.Name)
			number("imdbyear", t.Year)
		}
	}
}
