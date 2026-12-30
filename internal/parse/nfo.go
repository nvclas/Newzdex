package parse

import (
	"regexp"
	"strings"
)

// NFO is what can be read from the text that accompanies an upload.
type NFO struct {
	Name      string // name of the release
	IMDb      string // "tt" and digits
	TVDB      int
	TMDB      int
	TVmaze    int
	Series    bool // a series according to the link
	Minutes   int  // runtime
	Languages []string
}

var (
	imdbRe      = regexp.MustCompile(`(?i)\b(tt\d{7,9})\b`)
	tvdbRe      = regexp.MustCompile(`(?i)thetvdb\.com/\S*?(?:[?&]id=|series/)(\d{4,8})\b|\btvdb(?:[ ._-]?id)?[ .]*[:=#][ ]*(\d{4,8})\b`)
	tmdbRe      = regexp.MustCompile(`(?i)(?:themoviedb\.org|tmdb\.org)/(movie|tv)/(\d{1,8})`)
	tvmazeRe    = regexp.MustCompile(`(?i)tvmaze\.com/shows/(\d{1,8})`)
	nfoNameRe   = regexp.MustCompile(`(?i)\brelease(?:[ ._-]?(?:name|title|titel))?[ .·]*[:=][ .]*(\S.*)`)
	nfoSceneRe  = regexp.MustCompile(`[\pL\pN][\pL\pN+']*(?:[._][\pL\pN+()-]+){3,}-[\pL\pN]{2,20}\b`)
	runtimeRe   = regexp.MustCompile(`(?i)\b(?:runtime|duration|laufzeit|spielzeit|spieldauer|dauer|length|länge)[ .·]*[:=]?[ .]*(.*)`)
	clockRe     = regexp.MustCompile(`^(\d{1,2}):(\d{2}):\d{2}`)
	hoursRe     = regexp.MustCompile(`(?i)^(?:(\d{1,2}) ?(?:h|std|hrs?|hours?|stunden?)\.?[ ,:]*)?(?:(\d{1,3}) ?m)?`)
	languageRe  = regexp.MustCompile(`(?i)\b(?:language|sprache|audio|ton|tonspur)(?:s|n|en)?[ .·]*[:=][ .]*(.*)`)
	decorations = " \t│║|┃▌▐█▓▒░■*#=~<>"
)

// ReadNFO looks for names, IDs, runtime and languages.
func ReadNFO(text string) (n NFO) {
	n.IMDb = strings.ToLower(imdbRe.FindString(text))
	if m := tvdbRe.FindStringSubmatch(text); m != nil {
		n.TVDB, n.Series = atoi(m[1]+m[2]), true
	}
	if m := tmdbRe.FindStringSubmatch(text); m != nil {
		n.TMDB, n.Series = atoi(m[2]), n.Series || strings.EqualFold(m[1], "tv")
	}
	if m := tvmazeRe.FindStringSubmatch(text); m != nil {
		n.TVmaze, n.Series = atoi(m[1]), true
	}
	for line := range strings.Lines(text) {
		line = strings.Trim(line, decorations+"\r\n")
		if m := nfoNameRe.FindStringSubmatch(line); m != nil && n.Name == "" && Informative(m[1]) {
			n.Name = strings.Trim(m[1], decorations)
		}
		if m := runtimeRe.FindStringSubmatch(line); m != nil && n.Minutes == 0 {
			n.Minutes = minutes(m[1])
		}
		if m := languageRe.FindStringSubmatch(line); m != nil && n.Languages == nil {
			n.Languages = findLanguages(m[1], true)
		}
	}
	if scene := nfoSceneRe.FindString(text); n.Name == "" && Describe(scene).Video() {
		n.Name = scene
	}
	return n
}

// minutes understands "1h 52min", "112 min" and "01:52:07".
func minutes(text string) int {
	if m := clockRe.FindStringSubmatch(text); m != nil {
		return atoi(m[1])*60 + atoi(m[2])
	}
	m := hoursRe.FindStringSubmatch(text)
	return atoi(m[1])*60 + atoi(m[2])
}
