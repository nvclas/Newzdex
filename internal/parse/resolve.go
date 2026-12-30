package parse

import (
	"path"
	"regexp"
	"strings"
)

// Candidate is a possible real name for an upload with random names.
type Candidate struct{ Name, Source string }

var generic = set("sample video movie film clip cover folder disc disk cd cd1 cd2 dvd track audio setup readme info file" +
	" data archive backup proof screens subs untitled output image images new temp test unbekannt unknown part release")

// Informative tells whether a name is readable and says more than "video" or "cd1".
func Informative(name string) bool {
	if name == "" || len(name) > 250 || NameFlags(name) != 0 {
		return false
	}
	telling := 0
	for _, word := range Words(name) {
		if len(word) >= 3 && !generic[strings.ToLower(word)] && !IsObfuscated(word) && strings.ContainsFunc(word, isLetter) {
			telling++
		}
	}
	return telling > 0
}

// Distinctive tells whether a name can only mean this one film or episode. Then the same
// poster means the same upload by it, no matter how much time has passed.
func Distinctive(name string) bool {
	return Informative(name) && len(Words(name)) >= 4 && Describe(name).Video()
}

func isLetter(r rune) bool { return r > '9' }

// BestName picks the most meaningful name: film details count more than plain words,
// and in a tie the earlier candidate wins.
func BestName(candidates []Candidate) (best Candidate) {
	most := 0
	for _, c := range candidates {
		c.Name = strings.Trim(stripExtensions(path.Base(c.Name)), " .-")
		if !Informative(c.Name) {
			continue
		}
		points := min(len(Words(c.Name)), 12)
		if a := Describe(c.Name); a.Video() {
			points += 10
			if a.Group != "" {
				points += 5
			}
		}
		if points > most {
			best, most = c, points
		}
	}
	return best
}

var sampleRe = regexp.MustCompile(`(?i)(?:^|[^a-z])sample(?:[^a-z]|$)`)

// IsSample tells whether a file is a short excerpt of the film, such as
// "Sample/grp-film-sample.mkv".
func IsSample(name string) bool { return sampleRe.MatchString(name) }
