// Package parse takes Usenet subjects apart and rates names.
package parse

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Real subjects are much shorter; overlong ones are junk or an attack.
const maxSubject = 1000

// Part is the result of the quick split that runs for every header. Head and Tail
// are the same for all parts of a file.
type Part struct {
	Head, Tail    string
	Number, Total int
	YEnc          bool
}

// File describes a file. This analysis costs more and runs only once per file.
type File struct {
	Number  int // position in the upload, -1 = unknown
	Total   int // files in the upload, 0 = unknown
	Name    string
	Base    string // file name without archive and file extensions
	Volume  bool   // belongs to an archive set (rar, par2, …)
	Prefix  string // title text outside of the file name
	Subject string // subject, normalized to part 1
	Advert  bool   // there was only an advertisement instead of a title
}

var (
	counterRe   = regexp.MustCompile(`(?i)[(\[]\s*(\d{1,6})\s*(?:/|of|von)\s*(\d{1,6})\s*[)\]]`)
	fileOfRe    = regexp.MustCompile(`(?i)\b(?:file|datei)\s*(\d{1,5})\s*(?:/|of|von)\s*(\d{1,5})\b`)
	nameRe      = regexp.MustCompile(`[\pL\d][\pL\d._-]*`)
	quotedRe    = regexp.MustCompile(`"([^"]+)"`)
	yencRe      = regexp.MustCompile(`(?i)\byEnc\b`)
	sizeRe      = regexp.MustCompile(`(?i)[(\[]?\b\d+(?:[.,]\d+)?\s*[KMGT]i?B\b[)\]]?`)
	bracketRe   = regexp.MustCompile(`\[\s*([^\[\]]+?)\s*\]`)
	emptyRe     = regexp.MustCompile(`[(\[{]\s*[)\]}]`)
	separatorRe = regexp.MustCompile(`(?:\s[-–|:]+)+(\s|$)`)

	volumeRe = regexp.MustCompile(`(?i)(?:\.vol\d+[+-]\d+\.par2|\.par2|\.part\d+\.rar|\.rar|\.r\d{2,3}` +
		`|\.[s-z]\d{2}|\.\d{3}|\.7z|\.zip|\.sfv)$`)
	// Without quotes and in the middle of a subject, ".S01" and "H.264" are no volumes
	insideRe    = regexp.MustCompile(`(?i)[^.]\.(?:vol\d+[+-]\d+\.par2|par2|part\d+\.rar|rar|r\d{2,3}|(?:7z|zip|rar)\.\d{3}|7z|zip)$`)
	extensionRe = regexp.MustCompile(`(?i)\.(?:7z|rar|zip|par2|aac|ac3|ape|apk|appimage|avi|azw3|bat|bin|bz2|cbr|cbz` +
		`|cmd|com|cpl|csv|cue|deb|dmg|docx?|epub|exe|flac|gadget|gif|gz|hta|html?|img|iso|jar|jpe?g|json|jse?|lnk|log` +
		`|m2ts|m3u8?|m4a|m4b|m4v|mkv|mobi|mov|mp3|mp4|mpe?g|ms[ip]|nfo|nsp|nzb|odt|ogg|opus|pdf|pif|pkg|png|ps1|reg` +
		`|rpm|rtf|scr|srr|srs|srt|sub|tar|tgz|ts|txt|url|vb[es]|vob|wav|webm|wma|wmv|ws[fh]|xci|xz|zst)$`)
)

// SplitPart looks for the part counter "(7/50)". Written by hand instead of with a
// regex, because it is called for millions of headers.
func SplitPart(subject string) (Part, bool) {
	if subject == "" || len(subject) > maxSubject {
		return Part{}, false
	}
	yenc := lastIndexYEnc(subject)
	quote := strings.LastIndexByte(subject, '"')
	for open := strings.LastIndexByte(subject, '('); open >= 0; open = strings.LastIndexByte(subject[:open], '(') {
		number, total, end := readCounter(subject, open)
		if end < 0 || total == 0 || number > total {
			continue
		}
		// The counter belongs after the file name or yEnc, otherwise it counts files
		if yenc >= 0 && open < max(yenc, quote) && (open < quote || quote < 0) {
			break
		}
		if number == 0 { // (0/50) is only a description
			return Part{}, false
		}
		return Part{subject[:open], subject[end:], number, total, yenc >= 0}, true
	}
	return Part{Head: subject, Number: 1, Total: 1, YEnc: yenc >= 0}, true
}

func readCounter(s string, open int) (number, total, end int) {
	i := open + 1
	digits := func() int {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		value, start := 0, i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' && i-start < 7 {
			value = value*10 + int(s[i]-'0')
			i++
		}
		if i == start || i-start > 6 {
			return -1
		}
		for i < len(s) && s[i] == ' ' {
			i++
		}
		return value
	}
	if number = digits(); number < 0 || i >= len(s) || s[i] != '/' {
		return 0, 0, -1
	}
	i++
	if total = digits(); total < 0 || i >= len(s) || s[i] != ')' {
		return 0, 0, -1
	}
	return number, total, i + 1
}

func lastIndexYEnc(s string) int {
	for i := len(s) - 4; i >= 0; i-- {
		if s[i]|0x20 == 'y' && s[i+1]|0x20 == 'e' && s[i+2]|0x20 == 'n' && s[i+3]|0x20 == 'c' {
			return i
		}
	}
	return -1
}

// Canonical returns the subject of part 1 as it should appear in the NZB.
func (p Part) Canonical() string {
	p.Number = 1
	return p.Subject()
}

// Subject puts the subject together again.
func (p Part) Subject() string {
	if p.Total == 1 && p.Tail == "" {
		return p.Head
	}
	return p.Head + "(" + strconv.Itoa(p.Number) + "/" + strconv.Itoa(p.Total) + ")" + p.Tail
}

// Turn exchanges the two counters. Some posters write the article first and the file
// last, as in `"Film" - film.part07.rar [123/683] (7/58)`. ok is false if there
// are no two counters or no file name; without a second one it is the only file. name is
// that of the file. telling means that it belongs to a single file, so it cannot turn up
// in several places of a proper upload.
func (p Part) Turn() (turned Part, name string, telling, ok bool) {
	counter := fileCounter(p.Head)
	if counter == nil {
		return p, "", false, false
	}
	turned = p
	turned.Number, turned.Total = atoi(p.Head[counter[2]:counter[3]]), atoi(p.Head[counter[4]:counter[5]])
	place := "[" + strconv.Itoa(p.Number) + "/" + strconv.Itoa(p.Total) + "]"
	turned.Head = p.Head[:counter[0]] + place + p.Head[counter[1]:]
	file, ok := turned.Describe()
	if ok = ok && turned.Number > 0; !ok {
		return p, "", false, false
	}
	if !file.Volume && archiveRe.MatchString(file.Prefix) { // in quotes is the title, or behind the counter a different random name in every article
		title := ""
		if NameFlags(file.Name) == 0 || strings.IndexByte(p.Head, '"') < counter[0] {
			title = file.Name + " - "
		}
		turned.Head = title + place + ` - "` + file.Prefix + `" yEnc `
		return turned, file.Prefix, p.Total > 1 && numberedRe.MatchString(file.Prefix), true
	}
	named := file.Volume || extensionRe.MatchString(file.Name)
	return turned, file.Name, p.Total > 1 && named, named
}

// Style is how a subject goes on behind the counter of the files, without names and
// numbers. The same poster may use one with proper and one with mixed-up counters.
func (p Part) Style() string {
	counter := fileCounter(p.Head)
	if counter == nil {
		return ""
	}
	return nameRe.ReplaceAllString(p.Head[counter[1]:]+"()"+p.Tail, "x")
}

// fileCounter returns where the last "[7/58]" is in a subject and where its two numbers are.
func fileCounter(head string) (counter []int) {
	for _, m := range counterRe.FindAllStringSubmatchIndex(head, -1) {
		if number, total := atoi(head[m[2]:m[3]]), atoi(head[m[4]:m[5]]); total > 0 && number <= total {
			counter = m
		}
	}
	return counter
}

// Describe examines the file behind a subject. ok is false for text posts that
// contain no binary file.
func (p Part) Describe() (f File, ok bool) {
	f.Number, f.Subject = -1, p.Canonical()
	head := p.Head

	counter := fileCounter(head)
	if counter == nil {
		counter = fileOfRe.FindStringSubmatchIndex(head)
	}
	if counter != nil {
		f.Number, f.Total = atoi(head[counter[2]:counter[3]]), atoi(head[counter[4]:counter[5]])
		head = head[:counter[0]] + " - " + head[counter[1]:]
	}

	if quoted := quotedRe.FindAllStringSubmatch(head, -1); quoted != nil {
		last := quoted[len(quoted)-1]
		f.Name = strings.TrimSpace(last[1])
		f.Prefix = cleanPrefix(strings.ReplaceAll(head, last[0], " "))
	} else {
		rest := cleanPrefix(head)
		name := rest
		if i := strings.LastIndex(rest, " - "); i >= 0 {
			f.Prefix, name = cleanPrefix(rest[:i]), rest[i+3:]
		}
		if !extensionRe.MatchString(name) && !volumeRe.MatchString(name) {
			if title, volume := volumeInside(rest); volume != "" && (p.YEnc || p.Total > 1) {
				f.Prefix, name = title, volume
			} else if !p.YEnc {
				return f, false
			} else {
				f.Prefix, name = "", rest
			}
		}
		f.Name = name
	}
	f.Base = stripExtensions(f.Name)
	f.Volume = volumeRe.MatchString(f.Name)
	if f.Advert = f.Name != "" && Advert(f.Prefix, f.Base); f.Advert {
		f.Prefix = ""
	}
	return f, f.Name != ""
}

// volumeInside finds the archive volume in subjects that have it neither in quotes nor
// at the end: "x7Yq.part08.rar Film.2004.German" or "Film 2004 German x7Yq.part08.rar
// 512000". The title is what stands before it, otherwise what follows.
func volumeInside(text string) (title, volume string) {
	words := strings.Split(text, " ")
	for i, word := range words {
		if !insideRe.MatchString(word) {
			continue
		}
		if title = cleanPrefix(strings.Join(words[:i], " ")); title == "" {
			title = cleanPrefix(strings.Join(words[i+1:], " "))
		}
		return title, word
	}
	return "", ""
}

func stripExtensions(name string) string {
	// Remove volume extensions only once, otherwise "Film.H.264.rar" would become
	// "Film.H"
	base := name
	if shorter := volumeRe.ReplaceAllString(name, ""); shorter != "" {
		base = shorter
	}
	for {
		shorter := extensionRe.ReplaceAllString(base, "")
		if shorter == "" || shorter == base {
			return base
		}
		base = shorter
	}
}

// Extension returns the actual file extension ("x.iso.001" -> "iso").
func Extension(name string) string {
	inner := volumeRe.ReplaceAllString(name, "")
	if m := extensionRe.FindString(inner); m != "" {
		return strings.ToLower(m[1:])
	}
	return ""
}

func cleanPrefix(text string) string {
	text = sizeRe.ReplaceAllString(yencRe.ReplaceAllString(text, " "), " ")
	text = strings.Join(strings.Fields(emptyRe.ReplaceAllString(text, " ")), " ")
	text = strings.Trim(separatorRe.ReplaceAllString(text, " -$1"), " -–|:~*,;")
	// "[1234]-[group]-[title]": the longest block is the title
	if strings.HasPrefix(text, "[") && len(Words(bracketRe.ReplaceAllString(text, ""))) == 0 {
		longest := ""
		for _, m := range bracketRe.FindAllStringSubmatch(text, -1) {
			if len(m[1]) > len(longest) {
				longest = m[1]
			}
		}
		text = longest
	}
	letters := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 2 {
		return ""
	}
	return text
}

// Words splits at everything that is neither a letter nor a digit.
func Words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.Mn, r)
	})
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
