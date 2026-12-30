package store

import (
	"fmt"
	"strings"

	"newzdex/internal/parse"
)

// Splitting into search words happens here and not in PostgreSQL, whose parser takes
// "Big.Buck.Bunny" for a host name.

// foldAccents drops accents, so that "kase" also finds "Käse".
var foldAccents = func() *strings.Replacer {
	var pairs []string
	for plain, accented := range map[string]string{"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđ", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏő", "r": "ŕŗř", "s": "śŝşšș", "ss": "ß",
		"t": "ţťŧț", "u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž", "ae": "æ", "oe": "œ"} {
		for _, r := range accented {
			pairs = append(pairs, string(r), plain)
		}
	}
	return strings.NewReplacer(pairs...)
}()

func searchWords(text string) []string {
	return parse.Words(foldAccents.Replace(strings.ToLower(text)))
}

const (
	maxWords  = 400
	maxLetter = 100 // this many characters of a word count, beyond that it is nonsense anyway
)

// vector builds the search index of a release: the name counts fully (A), further
// names and attributes less (B). tags are markers for the search filters; with their
// colon no word that someone types can match them.
func vector(name string, others, tags []string) string {
	var b strings.Builder
	position := 0
	add := func(text string, weight byte) {
		for _, word := range searchWords(text) {
			if position++; position > maxWords {
				return
			}
			fmt.Fprintf(&b, "%s:%d%c ", quoteWord(word), position, weight)
		}
	}
	add(name, 'A')
	for _, other := range others {
		position++ // a gap, so that no phrase reaches across the border
		add(other, 'B')
	}
	for _, tag := range tags {
		b.WriteString(quoteWord(tag) + " ")
	}
	return b.String()
}

func quoteWord(word string) string {
	if runes := []rune(word); len(runes) > maxLetter {
		word = string(runes[:maxLetter])
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(word, `\`, `\\`), "'", "''") + "'"
}

// term is a search word. "web-dl" consists of two tokens; same are other terms for
// the same thing, because the search index also contains the uniform spelling.
type term struct {
	tokens, same []string
	exclude      bool // "-word"
}

// parseTerms takes an input apart. found is false if it contains nothing to search for.
func parseTerms(text string) (terms []term, found bool) {
	for _, word := range strings.Fields(text) {
		tokens := searchWords(word)
		if len(tokens) == 0 {
			continue
		}
		t := term{tokens: tokens, exclude: word[0] == '-' || word[0] == '!'}
		synonyms := parse.Synonyms(strings.Trim(word, "-!"))
		if synonyms == nil {
			synonyms = parse.Synonyms(strings.Join(tokens, ""))
		}
		for _, synonym := range synonyms {
			if words := searchWords(synonym); len(words) == 1 && !(len(tokens) == 1 && tokens[0] == words[0]) {
				t.same = append(t.same, words[0])
			}
		}
		terms, found = append(terms, t), found || !t.exclude
	}
	return terms, found
}

// tsquery turns search words into a safe query. With prefix the beginning of a word
// is enough.
func tsquery(terms []term, prefix bool) string {
	parts := make([]string, len(terms))
	for i, t := range terms {
		tokens := make([]string, len(t.tokens))
		for j, token := range t.tokens {
			if tokens[j] = quoteWord(token); prefix && !t.exclude && len(token) >= 3 {
				tokens[j] += ":*"
			}
		}
		if t.exclude {
			parts[i] = "!(" + strings.Join(append(quoteWords(t.same), "("+strings.Join(tokens, " <-> ")+")"), " | ") + ")"
		} else {
			parts[i] = "(" + strings.Join(append(quoteWords(t.same), "("+strings.Join(tokens, " & ")+")"), " | ") + ")"
		}
	}
	return strings.Join(parts, " & ")
}

func quoteWords(words []string) []string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = quoteWord(word)
	}
	return quoted
}

// searchQuery translates what was typed into the search field; "" means that there is
// nothing to search for.
func searchQuery(text string) string {
	terms, found := parseTerms(text)
	if !found {
		return ""
	}
	return tsquery(terms, true)
}

// tagQuery requires at least one marker from each choice.
func tagQuery(choices [][]string) string {
	parts := make([]string, len(choices))
	for i, tags := range choices {
		parts[i] = "(" + strings.Join(quoteWords(tags), " | ") + ")"
	}
	return strings.Join(parts, " & ")
}
