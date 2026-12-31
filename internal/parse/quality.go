package parse

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reasons why a release counts as junk. They are stored as a bit mask.
const (
	Obfuscated  = 1 << iota // nothing but a random name
	Garbled                 // garbled characters
	NoPayload               // only accompanying files such as par2, sfv, nfo
	Suspicious              // an executable that poses as media
	Implausible             // far too small for what the name promises
	Password                // the archive is protected with a password
	Damaged                 // checksum, archive header or file type are wrong
	Unavailable             // articles are missing on the server
	Duplicate               // the same upload is already there
	Blocked                 // the poster is on the block list
	Irreparable             // gaps for which there is no recovery data
	Bait                    // bait that wants to sell a password or a codec
	Mislabeled              // the picture is much smaller than stated
)

var (
	hexRe  = regexp.MustCompile(`^[0-9a-fA-F-]{20,}$`)
	flatRe = regexp.MustCompile(`^[A-Za-z0-9]{12,}$`)
	wordRe = regexp.MustCompile(`^(?:[A-Z]?[a-z]{2,}|[A-Z]{2,}|\d{1,4})+$`)

	sidecar = set("par2 sfv nfo nzb srr srs url txt jpg jpeg png gif log m3u m3u8 cue")
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// IsObfuscated recognizes random names like "a8f3c0…" or "xK9dQ2mZ7tLp4".
func IsObfuscated(name string) bool {
	if hexRe.MatchString(name) && strings.ContainsAny(name, "0123456789") &&
		strings.ContainsAny(strings.ToLower(name), "abcdef") {
		return true
	}
	if !flatRe.MatchString(name) {
		return false
	}
	vowels, digits, switches := 0, 0, 0
	var before byte
	for i := 0; i < len(name); i++ {
		c, kind := name[i], byte('l')
		if strings.IndexByte("aeiouyAEIOUY", c) >= 0 {
			vowels++
		}
		if c <= '9' {
			kind = 'd'
			digits++
		} else if c <= 'Z' {
			kind = 'u'
		}
		if before != 0 && kind != before {
			switches++
		}
		before = kind
	}
	if digits == len(name) {
		return len(name) >= 16
	}
	if vowels*100 < 15*len(name) {
		return true
	}
	// Words written together like "BigBuckBunny2008" are not random
	return !wordRe.MatchString(name) && switches*3 >= len(name)
}

// IsGarbled recognizes names that nobody can read.
func IsGarbled(name string) bool {
	useful, broken, total := 0, 0, 0
	for _, r := range name {
		total++
		switch {
		case r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Co, r):
			broken++
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			useful++
		}
	}
	return useful < 3 || useful*2 < total || broken*20 > total
}

// NameFlags decides whether a name is readable.
func NameFlags(name string) (flags int) {
	if IsObfuscated(name) {
		flags |= Obfuscated
	}
	if IsGarbled(name) {
		flags |= Garbled
	}
	return flags
}

// Unreadable returns reasons if neither title nor file name are readable.
func (f File) Unreadable() int {
	title := f.Prefix
	if archiveRe.MatchString(title) { // "x7Yq.rar" is no more readable than "x7Yq"
		title = stripExtensions(title)
	}
	if title != "" && NameFlags(title) == 0 {
		return 0
	}
	return NameFlags(f.Base)
}

// ChooseName picks the more meaningful one of title and file name.
func ChooseName(prefix, base string) string {
	if base != "" && Advert(prefix, base) {
		prefix = ""
	}
	prefix, base = withoutAdverts(prefix), withoutAdverts(base)
	if archiveRe.MatchString(prefix) { // "film.part07.rar" stands for all of its volumes
		prefix = stripExtensions(prefix)
	}
	unreadable := func(s string) bool { return s == "" || NameFlags(s) != 0 }
	switch {
	case unreadable(prefix):
		return base
	case unreadable(base):
		return prefix
	case creditRe.MatchString(base):
		return prefix + " - " + base
	case len(Words(prefix)) >= len(Words(base)):
		return prefix
	}
	return base
}
