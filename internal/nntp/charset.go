package nntp

import (
	"mime"
	"strings"
	"unicode/utf8"
)

var words = mime.WordDecoder{}

// decode converts a header to UTF-8 and removes control characters that XML forbids
// and that would otherwise make every NZB unusable.
func decode(raw []byte) string {
	ascii, clean := true, true
	for _, c := range raw {
		ascii = ascii && c < 0x80
		clean = clean && c >= ' ' && c != 0x7f
	}
	var text string
	switch {
	case ascii || utf8.Valid(raw):
		text = string(raw)
	default:
		text = fromCP1252(raw)
	}
	if strings.Contains(text, "=?") {
		if decoded, err := words.DecodeHeader(text); err == nil {
			text, ascii, clean = decoded, false, false
		}
	}
	if !ascii {
		text = repairMojibake(text)
	}
	if !clean {
		text = strings.Map(func(r rune) rune {
			if r < ' ' || r == 0x7f || r == 0xfffe || r == 0xffff {
				return -1
			}
			return r
		}, strings.ToValidUTF8(text, "\uFFFD"))
	}
	return strings.TrimSpace(text)
}

// meaning of 0x80–0x9F in Windows-1252
var cp1252 = [32]rune{0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160,
	0x2039, 0x0152, 0x8D, 0x017D, 0x8F, 0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC,
	0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178}

func fromCP1252(raw []byte) string {
	var b strings.Builder
	for _, c := range raw {
		if c >= 0x80 && c < 0xA0 {
			b.WriteRune(cp1252[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// repairMojibake makes doubly encoded text readable ("KÃ¤se" -> "Käse").
func repairMojibake(text string) string {
	if !strings.ContainsAny(text, "ÃÂâ") {
		return text
	}
	raw := make([]byte, 0, len(text))
	for _, r := range text {
		switch {
		case r < 0x80 || r >= 0xA0 && r <= 0xFF:
			raw = append(raw, byte(r))
		default:
			found := false
			for i, special := range cp1252 {
				if r == special {
					raw, found = append(raw, byte(0x80+i)), true
					break
				}
			}
			if !found {
				return text
			}
		}
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return text
}
