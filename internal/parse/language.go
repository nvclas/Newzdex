package parse

import (
	"regexp"
	"slices"
	"strings"
)

// languages connects ISO 639-1 codes with everything that stands for them in names,
// NFOs and media files. The first entry is the English name.
var languages = []struct{ code, words string }{
	{"de", "german deutsch ger deu"}, {"en", "english englisch eng"},
	{"fr", "french französisch francais truefrench vff vfq fre fra"}, {"es", "spanish spanisch castellano español esp spa"},
	{"it", "italian italienisch ita"}, {"nl", "dutch niederländisch flemish dut nld"}, {"pt", "portuguese portugiesisch por"},
	{"ru", "russian russisch rus"}, {"pl", "polish polnisch pol"}, {"cs", "czech tschechisch cze ces"},
	{"hu", "hungarian ungarisch hun"}, {"tr", "turkish türkisch tur"}, {"sv", "swedish schwedisch swe"},
	{"da", "danish dänisch dan"}, {"no", "norwegian norwegisch nor nob"}, {"fi", "finnish finnisch fin"},
	{"ja", "japanese japanisch jpn jap"}, {"ko", "korean koreanisch kor"}, {"zh", "chinese chinesisch mandarin chi zho"},
	{"hi", "hindi hin"}, {"ar", "arabic arabisch ara"}, {"uk", "ukrainian ukrainisch ukr"},
}

var languageCodes = func() map[string]string {
	codes := map[string]string{}
	for _, l := range languages {
		codes[l.code] = l.code
		for _, word := range strings.Fields(l.words) {
			codes[word] = l.code
		}
	}
	return codes
}()

// LanguageCode translates "ger", "Deutsch" or "de-DE" to "de"; anything unknown
// becomes "".
func LanguageCode(text string) string {
	text, _, _ = strings.Cut(strings.ToLower(text), "-")
	return languageCodes[text]
}

// LanguageName returns the English name "German" for "de".
func LanguageName(code string) string {
	name := languageName(code)
	return strings.ToUpper(name[:min(1, len(name))]) + name[min(1, len(name)):]
}

func languageName(code string) string {
	for _, l := range languages {
		if l.code == code {
			name, _, _ := strings.Cut(l.words, " ")
			return name
		}
	}
	return ""
}

// spellings are all words for a language that are unambiguous in a name.
func spellings(code string) (words []string) {
	for _, l := range languages {
		if l.code != code {
			continue
		}
		for _, word := range strings.Fields(l.words) {
			if len(word) > 3 || clearCodes[word] {
				words = append(words, word)
			}
		}
	}
	return words
}

var (
	// "German.Subbed" says nothing about the audio
	subtitledRe = regexp.MustCompile(`(?i)[\p{L}]+[ .-](?:subbed|subs?|subtitles|untertitel)\b|\bvostfr\b`)
	multiRe     = regexp.MustCompile(`(?i)\b(?:multi|ml|dual(?:[ .-]?(?:audio|lang))?)\b|(?:^|[^b ])[ .]dl\b`)
)

// Of the short codes only these clearly mean a language; "Dan" or "Fin" in a name
// are more likely something else.
var clearCodes = set("ger eng ita rus esp")

// findLanguages looks for languages in a name. In a line that is explicitly about
// the language (explicit), all codes count.
func findLanguages(text string, explicit bool) (codes []string) {
	for _, word := range Words(subtitledRe.ReplaceAllString(text, " ")) {
		word = strings.ToLower(word)
		if len(word) <= 3 && !explicit && !clearCodes[word] {
			continue
		}
		if code := languageCodes[word]; code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes
}

var (
	headWordRe = regexp.MustCompile(`[^ .]+`)
	// These stand between the language and the technical details, not in a title
	extras = set("doku dokumentation docu dubbed dl ml ws md ld line fs uncut unrated extended remastered internal complete blu ray rip hd hdrip")
)

// languageAtEnd returns the position of a language that ends the part of a name before
// the details, otherwise 0. It may be followed by extras such as "DOKU". Before a year
// or an episode (dated) it takes these or brackets to be certain: "Title.German.DL.2002"
// is, "The.Good.German.2006" is not.
func languageAtEnd(head string, dated bool) (at int, certain bool) {
	words := headWordRe.FindAllStringIndex(head, -1)
	for n := len(words) - 1; n > 0; n-- {
		raw := head[words[n][0]:words[n][1]]
		word := strings.ToLower(strings.Trim(raw, "()[]{}-–|,"))
		if len(word) > 3 && languageCodes[word] != "" {
			if subtitledRe.MatchString(head[words[n][0]:]) {
				return 0, false
			}
			return words[n][0], !dated || n < len(words)-1 || strings.ContainsAny(raw, "([{")
		}
		if word != "" && !extras[word] && !isExtraLabel(word) {
			return 0, false
		}
	}
	return 0, false
}

func isExtraLabel(word string) bool {
	for _, list := range [][]label{sources, audios, versions} {
		if l, at := match(list, word); at == 0 && l.re.FindString(word) == word {
			return true
		}
	}
	return false
}

// WithoutLanguage returns what a title that ends in a language may be called instead:
// "Caligula UNCUT GERMAN" from "Caligula.UNCUT.GERMAN.1979" is "Caligula UNCUT" or
// "Caligula". Only a search can tell this from "The Good German".
func WithoutLanguage(title string) (shorter []string) {
	words := strings.Fields(title)
	end := len(words) - 1
	if end < 1 {
		return nil
	}
	if last := strings.ToLower(strings.Trim(words[end], "()[]")); len(last) <= 3 || languageCodes[last] == "" {
		return nil
	}
	shorter = append(shorter, strings.Join(words[:end], " "))
	for end > 1 && extras[strings.ToLower(words[end-1])] {
		end--
		shorter = append(shorter, strings.Join(words[:end], " "))
	}
	return shorter
}
