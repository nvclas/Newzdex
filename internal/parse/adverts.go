package parse

import (
	"regexp"
	"strings"
)

var (
	archiveRe  = regexp.MustCompile(`(?i)\.(?:part\d+\.rar|rar|r\d{2,3}|7z\.\d{3}|vol\d+[+-]\d+\.par2|par2)$`)
	numberedRe = regexp.MustCompile(`(?i)\.(?:part\d+\.rar|r\d{2,3}|7z\.\d{3}|vol\d+[+-]\d+\.par2)$`)
	arrowsRe   = regexp.MustCompile(`[<>]+`)
	advertRe   = regexp.MustCompile(`(?i)https?:|www\.|\b[a-z\d-]{3,}\.(?:org|com|info|eu|net|to|cc|biz|nl|cx|in|ws|me|tv)\b|\b(?:sponsored|powered|brought|presented) by\b|\bhave fun\b`)
	presentsRe = regexp.MustCompile(`(?i)^uploader[. _]presents[-. _]+`)
	// "Ger Dub By Somebody 1080p" is no name, the title stands before it
	creditRe = regexp.MustCompile(`(?i)^(?:[(\[]?(?:german|ger|jpn|jap|eng|dup|dub|sup|sub)[)\]]?[ ._]+){1,4}by[ ._]`)
	// "Gate 2 - powerd by example.com ID - 1335129392 - Film.2010": the number of a forum post
	postRe     = regexp.MustCompile(`(?i)^(?:gate ?\d+ ?- ?)?(?:powere?d by \S+ )?ID ?- ?\d{6,} ?- ?`)
	trailersRe = regexp.MustCompile(`(?:[\s-]*\[[^\[\]]*\])+\s*$`)
	tellingRe  = regexp.MustCompile(`(?i)\d{3,4}[pi]\b|german|\b(?:19|20)\d\d\b`)
	noticeRe   = regexp.MustCompile(`(?i)\([^()]*(?:https?:|www\.)[^()]*\)|\[[^\[\]]*(?:https?:|www\.)[^\[\]]*\]`)
)

// withoutAdverts takes out what forums wrap around a title, for example
// ">forum.example.org>Film.2010.German.x264-GRP<have fun>", "Uploader.Presents-Film",
// "ID - 1273810493 - Film" or "Film [somebody for example.info]-[somebody123]".
func withoutAdverts(text string) string {
	text = withoutArrows(text)
	short := postRe.ReplaceAllString(text, "")
	if trailers := trailersRe.FindString(short); advertRe.MatchString(trailers) && !tellingRe.MatchString(trailers) {
		short = strings.TrimSuffix(short, trailers)
	}
	if strings.TrimSpace(short) == "" {
		return text
	}
	return short
}

func withoutArrows(text string) string {
	text = presentsRe.ReplaceAllString(text, "")
	if !strings.ContainsAny(text, "<>") {
		if shorter := strings.TrimSpace(noticeRe.ReplaceAllString(text, " ")); len(Words(shorter)) > 1 {
			return shorter
		}
		return text
	}
	if !strings.ContainsAny(text[:1], "<>") && !advertRe.MatchString(text) {
		return text // "Me <3 you"
	}
	best, most := text, 0
	for _, piece := range arrowsRe.Split(text, -1) {
		piece = strings.Trim(noticeRe.ReplaceAllString(piece, " "), " -–|:~*,;")
		score := len(Words(piece))
		if advertRe.MatchString(piece) {
			score -= 100
		}
		if Describe(piece).Video() {
			score += 200
		}
		if piece != "" && score > most {
			best, most = piece, score
		}
	}
	return best
}
