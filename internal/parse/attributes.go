package parse

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"newzdex/internal/media"
)

// Attributes is what a name in scene or P2P style says about its content. Season and
// Episode are -1 if missing; season 0 holds the extras. An episode without a season is
// counted through, as in "Show.E446".
type Attributes struct {
	Title       string   `json:"title"`
	Year        int      `json:"year"`
	Season      int      `json:"season"`
	Episode     int      `json:"episode"`
	LastEpisode int      `json:"last_episode"` // greater than Episode for double episodes
	AirDate     string   `json:"air_date"`
	Resolution  string   `json:"resolution"`
	Source      string   `json:"source"`
	Codec       string   `json:"codec"`
	HDR         string   `json:"hdr"`
	Audio       string   `json:"audio"`
	Channels    string   `json:"channels"`
	Languages   []string `json:"languages"` // ISO 639-1
	Multi       bool     `json:"multi"`     // several audio tracks
	Version     string   `json:"version"`   // PROPER, REPACK
	Group       string   `json:"group"`

	// FullTitle is set if only a film database can tell whether the title ends with the
	// language or the episode: "The Good German", "Ghiblies Episode 2"
	FullTitle string `json:"full_title,omitempty"`
}

// label maps different spellings to one name. points count towards the quality
// score, search is the word for the search index.
type label struct {
	name   string
	points int
	search string
	re     *regexp.Regexp
}

func labels(rows ...[4]string) (list []label) {
	for _, row := range rows {
		points, _ := strconv.Atoi(row[1])
		list = append(list, label{row[0], points, row[2], regexp.MustCompile(`(?i)\b(?:` + row[3] + `)`)})
	}
	return list
}

// In each list the first match wins, so the more specific entries come first.
var (
	resolutions = labels(
		[4]string{"2160p", "40", "2160p", `2160[pi]\b|3840 ?x ?\d{4}\b|4k\b|uhd\b`},
		[4]string{"1440p", "37", "1440p", `1440[pi]\b|2560 ?x ?\d{3,4}\b|wqhd\b`},
		[4]string{"1080p", "34", "1080p", `1080[pi]\b|1920 ?x ?\d{3,4}\b|fhd\b|full[ .-]?hd\b`},
		[4]string{"720p", "24", "720p", `720[pi]\b|1280 ?x ?\d{3}\b`},
		[4]string{"576p", "12", "576p", `576[pi]\b`},
		[4]string{"480p", "10", "480p", `480[pi]\b`})
	sources = labels(
		[4]string{"Remux", "30", "remux", `(?:bd)?remux\b`},
		[4]string{"WEBRip", "20", "webrip", `web[ .-]?rip\b`},
		[4]string{"WEB-DL", "26", "webdl", `web[ .-]?dl\b|web\b`},
		[4]string{"BluRay", "28", "bluray", `blu[ .-]?ray\b|bd[ .-]?rip\b|br[ .-]?rip\b|bd(?:25|50|66|100)\b`},
		[4]string{"HDTV", "16", "hdtv", `u?hdtv(?:[ .-]?rip)?\b|pdtv\b|dvb\b|dsr\b|tv[ .-]?rip\b`},
		[4]string{"DVD", "12", "dvd", `dvd[ .-]?(?:rip|scr|r|5|9)?\b`},
		[4]string{"Cam", "-40", "cam", `(?:hd)?cam(?:[ .-]?rip)?\b|telesync\b|hd[ .-]?ts\b|telecine\b|hd[ .-]?tc\b|screener\b|workprint\b`})
	codecs = labels(
		[4]string{"AV1", "15", "av1", `av1\b`},
		[4]string{"H.265", "14", "h265", `[xh][ .]?265\b|hevc\b`},
		[4]string{"H.264", "12", "h264", `[xh][ .]?264\b|avc\b`},
		[4]string{"VP9", "10", "vp9", `vp9\b`},
		[4]string{"XviD", "2", "xvid", `xvid\b|divx\b`},
		[4]string{"MPEG-2", "2", "mpeg2", `mpeg[ .-]?2\b`})
	ranges = labels(
		[4]string{"Dolby Vision", "4", "dolbyvision", `dolby[ .]?vision\b|dovi\b|dv\b`},
		[4]string{"HDR10+", "4", "hdr10plus", `hdr10(?:\+|plus|p\b)`},
		[4]string{"HDR", "3", "hdr", `hdr(?:10)?\b`})
	audios = labels(
		[4]string{"TrueHD", "12", "truehd", `true[ .-]?hd`},
		[4]string{"DTS-HD", "12", "dtshd", `dts[ .-]?hd|dts[ .-]?x\b`},
		[4]string{"FLAC", "11", "flac", `flac`},
		[4]string{"PCM", "10", "pcm", `l?pcm`},
		[4]string{"DTS", "9", "dts", `dts[dl]?(?:\d|\b)`},
		[4]string{"E-AC-3", "8", "eac3", `e[ .-]?ac[ .-]?3d?|ddpa?(?:\d|\b)|dd\+`},
		[4]string{"AC-3", "7", "ac3", `ac[ .-]?3d?(?:\d|\b)|dd(?:\d|\b)`},
		[4]string{"Opus", "6", "opus", `opus`},
		[4]string{"AAC", "5", "aac", `aac`},
		[4]string{"MP3", "3", "mp3", `mp3\b|320 ?kbps\b`})
	versions = labels(
		[4]string{"REPACK", "1", "", `repack\d?\b`}, [4]string{"PROPER", "1", "", `proper\b`}, [4]string{"RERIP", "1", "", `rerip\b`})
)

// trait is an attribute that can be searched and filtered by.
type trait struct {
	name   string
	labels []label
	of     func(Attributes) string
}

var traits = []trait{
	{"resolution", resolutions, func(a Attributes) string { return a.Resolution }},
	{"source", sources, func(a Attributes) string { return a.Source }},
	{"codec", codecs, func(a Attributes) string { return a.Codec }},
	{"hdr", ranges, func(a Attributes) string { return a.HDR }},
	{"audio", audios, func(a Attributes) string { return a.Audio }},
}

func match(list []label, text string) (label, int) {
	for _, l := range list {
		if at := l.re.FindStringIndex(text); at != nil {
			return l, at[0]
		}
	}
	return label{}, len(text)
}

var (
	statedRe    = regexp.MustCompile(`(?i)\b(2160|1440|1080|720|576|480)[pi]\b`)
	bareRe      = regexp.MustCompile(`\b(?:2160|1440|1080|720)\b`)
	gapRe       = regexp.MustCompile(`(?i)\b(2160|1440|1080|720|576|480) ([pi])\b`)
	gluedEndRe  = regexp.MustCompile(`(?i)((?:2160|1440|1080|720|576|480)[pi])([\pL\d])`)
	gluedHeadRe = regexp.MustCompile(`(?i)(\pL)((?:2160|1440|1080|720|576|480)[pi]\b)`)
	episodesRe  = regexp.MustCompile(`(?i)\bS(\d{1,2})[ ._-]?E(\d{1,4})(?:[ ._-]?-?E(\d{1,4})|-(\d{1,3})\b)?`)
	crossRe     = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	seasonRe    = regexp.MustCompile(`(?i)\b(?:S|(?:Season|Staffel)[ ._]?)(\d{1,2})\b`)
	countedRe   = regexp.MustCompile(`(?i)[^\pL\d](?:E(\d{2,4})|(Ep|Episode|Folge)[ .-]*(\d{1,4}))(?:[ .+-]*E(\d{2,4})|-(\d{2,4}))?\b`)
	rangeRe     = regexp.MustCompile(`(?i)[^\pL\d]E\d{2,3} ?- ?E\d{2,3}\b`)
	airDateRe   = regexp.MustCompile(`\b((?:19|20)\d{2})[ .-](0[1-9]|1[0-2])[ .-](0[1-9]|[12]\d|3[01])\b`)
	starWarsRe  = regexp.MustCompile(`(?i)\b(?:star[ .]wars|krieg[ .]der[ .]sterne)[ .-]*$`)
	yearRe      = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
	channelsRe  = regexp.MustCompile(`(?:^|\D)([1257][ .][01])(?:\D|$)`)
	groupRe     = regexp.MustCompile(`-([A-Za-z0-9]{2,20})$`)
	leadGroupRe = regexp.MustCompile(`^\[([\pL\d -]{2,25})\][ ._]*(\S.*)$`)
	tailRe      = regexp.MustCompile(`(?:\s*[\[(][^\[\]()]*[\])])+$`)
)

// mostEpisodes is the most that one upload contains.
const mostEpisodes = 500

// mentionsLines is a cheap test that saves most names the closer look.
func mentionsLines(text string) bool {
	return slices.ContainsFunc([]string{"2160", "1440", "1080", "720", "576", "480"}, func(lines string) bool { return strings.Contains(text, lines) })
}

// tidyResolution separates "HDTV1080p", "1080px264" and "1080i50" and closes the gap
// in "1080 p".
func tidyResolution(text string) string {
	if !mentionsLines(text) || statedRe.MatchString(text) {
		return text
	}
	text = gapRe.ReplaceAllString(text, "$1$2")
	return gluedHeadRe.ReplaceAllString(gluedEndRe.ReplaceAllString(text, "$1 $2"), "$1 $2")
}

// Describe takes a name apart.
func Describe(name string) Attributes {
	a := Attributes{Season: -1, Episode: -1, LastEpisode: -1, Languages: []string{}}
	text := tidyResolution(strings.TrimSpace(strings.ReplaceAll(name, "_", " ")))
	if m := leadGroupRe.FindStringSubmatch(text); m != nil { // "[Group] Title - 01 [1080p]"
		a.Group, text = m[1], m[2]
	}
	end := a.findEpisode(text)

	resolution, at := match(resolutions, text)
	end = min(end, at)
	if stated := statedRe.FindStringSubmatch(text); stated != nil { // "1080p.UHD.BluRay" is not a 4K film
		resolution.name = stated[1] + "p"
	}
	codec, at := match(codecs, text)
	end = min(end, at)
	marked := end < len(text) || rangeRe.MatchString(text) // only now are year, source and group unambiguous
	if marked && !a.Series() {
		end = a.findCounted(text[:end])
	}
	if at := a.findYear(text, end); at > 0 {
		end = min(end, at)
	}
	details := text[end:]
	if marked && resolution.name == "" {
		if bare := bareRe.FindString(details); bare != "" { // "2012.German.1080.BluRay.x264"
			resolution.name = bare + "p"
		}
	}
	source, at := match(sources, details)
	if at == len(details) && !marked { // "Title.German.WEBRip-GRP" without further details
		if source, at = match(sources[:5], text); at > 0 && at < len(text) {
			end = min(end, at)
			details, marked = text[end:], true
		}
	}
	hdr, _ := match(ranges, details)
	audio, _ := match(audios, details)
	version, _ := match(versions, details)
	a.Resolution, a.Source, a.Codec, a.HDR = resolution.name, source.name, codec.name, hdr.name
	a.Audio, a.Version = audio.name, version.name
	if m := channelsRe.FindStringSubmatch(details); m != nil && a.Video() {
		a.Channels = strings.ReplaceAll(m[1], " ", ".")
	}
	if !a.Video() { // for books, music and software none of this is certain
		a.Title, a.Group = strings.Join(strings.Fields(text), " "), ""
		return a
	}
	a.Languages = append(a.Languages, findLanguages(details, false)...)
	if len(a.Languages) == 0 { // "Title.German.DOKU.720p"
		if at, certain := languageAtEnd(text[:end], a.Year > 0 || a.Series()); at > 0 && certain {
			details, end = text[at:], at
			a.Languages = append(a.Languages, findLanguages(details, false)...)
		} else if at > 0 {
			a.FullTitle = cleanTitle(text[:end], nil)
		}
	}
	a.Multi = multiRe.MatchString(details)
	if m := groupRe.FindStringSubmatch(tailRe.ReplaceAllString(text, "")); m != nil && a.Group == "" && !isLabel(m[1]) {
		a.Group = m[1]
	}
	a.Title = cleanTitle(text[:end], a.Languages)
	return a
}

// Video tells whether the name describes a film or a series.
func (a Attributes) Video() bool {
	return a.Resolution != "" || a.Codec != "" || a.Series() || a.Year > 0 && a.Source != "" ||
		a.Source == "WEB-DL" || a.Source == "WEBRip" || a.Source == "BluRay" || a.Source == "HDTV"
}

func (a Attributes) Series() bool { return a.Season >= 0 || a.Counted() || a.AirDate != "" }

// Counted tells whether the episodes are numbered without seasons.
func (a Attributes) Counted() bool { return a.Season < 0 && a.Episode >= 0 }

// findEpisode returns the position where the episode starts, otherwise the end.
func (a *Attributes) findEpisode(text string) int {
	if m := episodesRe.FindStringSubmatchIndex(text); m != nil {
		a.Season, a.Episode = atoi(text[m[2]:m[3]]), atoi(text[m[4]:m[5]])
		a.LastEpisode = a.Episode
		for _, i := range []int{6, 8} {
			if m[i] >= 0 {
				a.LastEpisode = max(a.Episode, atoi(text[m[i]:m[i+1]]))
			}
		}
		return m[0]
	}
	if m := crossRe.FindStringSubmatchIndex(text); m != nil {
		a.Season, a.Episode = atoi(text[m[2]:m[3]]), atoi(text[m[4]:m[5]])
		a.LastEpisode = a.Episode
		return m[0]
	}
	if m := airDateRe.FindStringSubmatchIndex(text); m != nil && m[0] > 0 {
		a.AirDate = text[m[2]:m[3]] + "-" + text[m[4]:m[5]] + "-" + text[m[6]:m[7]]
		return m[0]
	}
	if m := seasonRe.FindStringSubmatchIndex(text); m != nil && m[0] > 0 {
		a.Season = atoi(text[m[2]:m[3]])
		return m[0]
	}
	return len(text)
}

// findCounted looks for episodes without a season: "Show.E446" or "Show - Folge 12". Audio
// books are numbered like that as well, so it takes the details of a video behind it.
func (a *Attributes) findCounted(text string) int {
	m := countedRe.FindStringSubmatchIndex(text)
	if m == nil || len(Words(text[:m[0]])) == 0 {
		return len(text)
	}
	number := m[2:4]
	if number[0] < 0 {
		number = m[6:8]
		if strings.EqualFold(text[m[4]:m[5]], "episode") && filmEpisode(text[:m[0]], text[number[0]:number[1]], text[number[1]:]) {
			return len(text)
		}
	}
	a.Episode = atoi(text[number[0]:number[1]])
	a.LastEpisode = a.Episode
	if m[4] >= 0 && strings.EqualFold(text[m[4]:m[5]], "episode") {
		a.FullTitle = cleanTitle(text[:number[1]], nil)
	}
	for _, i := range []int{8, 10} {
		if m[i] < 0 {
			continue
		}
		if last := atoi(text[m[i]:m[i+1]]); last-a.Episode < mostEpisodes { // "E05-720" is a resolution
			a.LastEpisode = max(a.Episode, last)
		}
	}
	return m[0]
}

// EpisodeInTitle tells whether this is or may be a film with "Episode 2" in its title.
func (a Attributes) EpisodeInTitle() bool {
	return a.FullTitle != "" && len(WithoutLanguage(a.FullTitle)) == 0
}

// AsFilm is the decision that the episode belongs to the title.
func (a Attributes) AsFilm() Attributes {
	a.Title, a.Season, a.Episode, a.LastEpisode = a.FullTitle, -1, -1, -1
	return a
}

// WithLanguage is the decision that the title ends with the language. It is the usual
// case, so it counts until the film database has been asked (asked). The title only
// becomes shorter after that.
func (a Attributes) WithLanguage(asked bool) Attributes {
	shorter := WithoutLanguage(a.FullTitle)
	if len(shorter) == 0 || len(a.Languages) > 0 {
		return a
	}
	a.Languages = findLanguages(strings.TrimPrefix(a.FullTitle, shorter[0]), false)
	if asked {
		a.Title = shorter[len(shorter)-1]
	}
	return a
}

// filmEpisode tells whether "Episode 5" belongs to the title of a film: "Star Wars Episode 5",
// "Strong World Episode 0", "Midnight Episode 1950" or, with the year right behind it,
// "Ghiblies Episode 2 2002". "Show.E105.2007" on the other hand is an episode.
func filmEpisode(before, number, after string) bool {
	if starWarsRe.MatchString(before) || atoi(number) == 0 || isYear(number) {
		return true
	}
	for _, word := range headWordRe.FindAllString(after, -1) {
		word = strings.ToLower(strings.Trim(word, "()[]{}-–|,"))
		switch {
		case isYear(word):
			return true
		case word != "" && languageCodes[word] == "" && !besideLanguage[word]:
			return false
		}
	}
	return false
}

var besideLanguage = set("subbed dubbed dl ml")

func isYear(word string) bool {
	return len(word) == 4 && yearRe.MatchString(word) && atoi(word) <= time.Now().Year()+1
}

// findYear takes the last plausible year before the technical details. That way
// "2012" stays a title in "2012.2009.1080p".
func (a *Attributes) findYear(text string, end int) (at int) {
	for _, m := range yearRe.FindAllStringIndex(text[:end], -1) {
		if year := atoi(text[m[0]:m[1]]); m[0] > 0 && year <= time.Now().Year()+1 {
			a.Year, at = year, m[0]
		}
	}
	return at
}

// The ends of "WEB-DL", "DTS-HD" or "Blu-ray" are not a group.
var labelEnds = set("dl hd ma x ray rip")

func isLabel(word string) bool {
	for _, list := range [][]label{resolutions, sources, codecs, ranges, audios, versions} {
		if l, at := match(list, word); at == 0 && l.re.FindString(word) == word {
			return true
		}
	}
	return labelEnds[strings.ToLower(word)] || !strings.ContainsFunc(word, func(r rune) bool { return r > '9' })
}

// cleanTitle turns "Der.lange.Weg.German." into the title "Der lange Weg".
func cleanTitle(text string, known []string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '.' })
	for len(words) > 1 {
		last := strings.Trim(words[len(words)-1], "([{-–|])}")
		if last != "" && !(slices.Contains(known, languageCodes[strings.ToLower(last)]) && len(last) > 3) {
			break
		}
		words = words[:len(words)-1]
	}
	return strings.Trim(strings.Join(words, " "), " -–|([{")
}

// Complete adds what the name leaves open, taken from the headers, the NFO and the
// names of the files. On the language, the audio tracks themselves have the last word.
func (a Attributes) Complete(info *media.Info, nfo NFO, files ...string) Attributes {
	if info != nil && info.Height > 0 {
		a.Codec = cmp.Or(a.Codec, info.Codec)
		a.Resolution = cmp.Or(a.Resolution, resolutionOf(info.Width, info.Height))
	}
	for i := 0; i < len(files) && a.Resolution == "" && a.Video(); i++ {
		if mentionsLines(files[i]) {
			a.Resolution = Describe(files[i]).Resolution
		}
	}
	var spoken []string
	if info != nil {
		for _, track := range info.Audio {
			a.Audio = cmp.Or(a.Audio, track.Codec)
			if a.Channels == "" && track.Channels > 0 {
				a.Channels = map[int]string{1: "1.0", 2: "2.0", 6: "5.1", 8: "7.1"}[track.Channels]
			}
			if code := LanguageCode(track.Language); code != "" && !slices.Contains(spoken, code) {
				spoken = append(spoken, code)
			}
		}
		a.Multi = a.Multi || len(spoken) > 1
	}
	switch {
	case len(spoken) > 0:
		a.Languages = spoken
	case len(a.Languages) == 0 && len(nfo.Languages) > 0:
		a.Languages = nfo.Languages
	}
	return a
}

func resolutionOf(width, height int) string {
	for _, name := range []string{"2160p", "1440p", "1080p", "720p"} {
		if limit := limits[name]; width >= limit.width || height >= limit.height {
			return name
		}
	}
	if height > 480 {
		return "576p"
	}
	return "480p"
}

// Normalized is the name in a uniform spelling, such as
// "Big.Buck.Bunny.2008.1080p.WEB-DL.H.264-GRP". Without film details it stays empty.
func (a Attributes) Normalized() string {
	if !a.Video() || a.Title == "" {
		return ""
	}
	parts := strings.Fields(a.Title)
	add := func(text string) {
		if text != "" {
			parts = append(parts, text)
		}
	}
	if a.Year > 0 && !a.Series() {
		add(strconv.Itoa(a.Year))
	}
	add(a.Code())
	add(a.Version)
	for _, code := range a.Languages {
		add(strings.ToUpper(languageName(code)))
	}
	if a.Multi {
		add("MULTi")
	}
	add(a.Resolution)
	add(a.Source)
	add(strings.ReplaceAll(a.HDR, "Dolby Vision", "DV"))
	add(a.Audio)
	add(a.Channels)
	add(a.Codec)
	name := strings.Join(parts, ".")
	if a.Group != "" {
		name += "-" + a.Group
	}
	return name
}

// Code is the episode as "S01E03" or "E446", the season as "S01" or the air date.
func (a Attributes) Code() string {
	two := func(n int) string { return strconv.Itoa(n/10) + strconv.Itoa(n%10) }
	season := ""
	if a.Season >= 0 {
		season = "S" + two(a.Season)
	}
	switch {
	case a.Episode < 0:
		return cmp.Or(season, a.AirDate)
	case a.LastEpisode > a.Episode:
		return season + "E" + two(a.Episode) + "-E" + two(a.LastEpisode)
	}
	return season + "E" + two(a.Episode)
}

// Quality rates the quality from 0 to 100, so that better releases are listed first.
func (a Attributes) Quality() int {
	points := 0
	for _, pair := range []struct {
		list []label
		name string
	}{{resolutions, a.Resolution}, {sources, a.Source}, {codecs, a.Codec}, {ranges, a.HDR}, {audios, a.Audio}, {versions, a.Version}} {
		for _, l := range pair.list {
			if l.name == pair.name {
				points += l.points
			}
		}
	}
	return min(max(points, 0), 100)
}

// SearchWords are uniform terms for the search index, so that "x264" also finds
// "H.264" and "deutsch" also finds "German".
func (a Attributes) SearchWords() (words []string) {
	for _, t := range traits {
		if word := t.value(a); word != "" {
			words = append(words, word)
		}
	}
	for _, code := range a.Languages {
		words = append(words, languageName(code))
	}
	if a.Counted() && a.LastEpisode == a.Episode { // programs search for "Show 446"
		words = append(words, fmt.Sprintf("%02d", a.Episode))
	}
	return words
}

func (t trait) value(a Attributes) string {
	name := t.of(a)
	for _, l := range t.labels {
		if l.name == name {
			return l.search
		}
	}
	return ""
}

// Synonyms returns all terms that mean the same as a search word: "2160p" for "4k"
// and "german" for "deutsch".
func Synonyms(word string) []string {
	for _, t := range traits {
		for _, l := range t.labels {
			if l.re.FindString(word) == word && !strings.EqualFold(word, "web") {
				return []string{l.search}
			}
		}
	}
	if len(word) >= 3 {
		return spellings(languageCodes[strings.ToLower(word)])
	}
	return nil
}

// Norm unifies a name, so that "Foo_2010_WEBDL_x264" and "Foo.2010.WEB-DL.H.264" are
// recognized as the same upload.
func Norm(name string) string {
	text := strings.ReplaceAll(name, "_", " ")
	for _, t := range traits {
		if l, at := match(t.labels, text); at < len(text) {
			at := l.re.FindStringIndex(text)
			text = text[:at[0]] + " " + l.search + " " + text[at[1]:]
		}
	}
	return strings.ToLower(strings.Join(Words(text), " "))
}
