package check

import (
	"strings"
	"unicode/utf8"
)

// NFO files are mostly written in the DOS code page 437, which includes the block
// graphics.
const codepage437 = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀" +
	"αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0"

var dosRunes = []rune(codepage437)

func decodeNFO(raw []byte) string {
	text := string(raw)
	if !utf8.Valid(raw) {
		var b strings.Builder
		for _, c := range raw {
			if c >= 0x80 {
				b.WriteRune(dosRunes[c-0x80])
			} else {
				b.WriteByte(c)
			}
		}
		text = b.String()
	}
	text = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.TrimPrefix(text, "\uFEFF"))
	return strings.Trim(text, "\n")
}
