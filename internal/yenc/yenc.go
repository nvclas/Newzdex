// Package yenc decodes binary data from Usenet articles.
package yenc

import (
	"bytes"
	"errors"
	"hash/crc32"
	"strconv"
)

// Part is a decoded article, that is a piece of a file.
type Part struct {
	Name     string // file name according to the yEnc header
	FileSize int64
	Offset   int64 // position of the piece in the file
	Data     []byte
	Damaged  bool // checksum or length are wrong
}

var ErrNoYEnc = errors.New("article contains no yEnc data")

// Decode processes the body of an article, lines separated by \n.
func Decode(body []byte) (part Part, err error) {
	line, rest := cutLine(body)
	for !bytes.HasPrefix(line, []byte("=ybegin ")) {
		if len(rest) == 0 {
			return part, ErrNoYEnc
		}
		line, rest = cutLine(rest)
	}
	header, name, _ := bytes.Cut(line, []byte(" name="))
	part.Name = string(bytes.TrimSpace(name))
	part.FileSize = number(header, "size")
	expected := part.FileSize

	if bytes.HasPrefix(rest, []byte("=ypart ")) {
		line, rest = cutLine(rest)
		begin, end := number(line, "begin"), number(line, "end")
		part.Offset, expected = max(0, begin-1), end-begin+1
	}

	part.Data = make([]byte, 0, len(rest))
	finished := false
	for len(rest) > 0 {
		line, rest = cutLine(rest)
		if bytes.HasPrefix(line, []byte("=yend")) {
			finished = true
			break
		}
		part.Data = decodeLine(part.Data, line)
	}
	part.Damaged = !finished || int64(len(part.Data)) != expected || !checksumMatches(line, part.Data)
	return part, nil
}

func cutLine(data []byte) (line, rest []byte) {
	line, rest, _ = bytes.Cut(data, []byte{'\n'})
	return bytes.TrimSuffix(line, []byte{'\r'}), rest
}

func decodeLine(out, line []byte) []byte {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '=' && i+1 < len(line) {
			i++
			c = line[i] - 64
		}
		out = append(out, c-42)
	}
	return out
}

// checksumMatches compares the checksum. In files with several parts crc32 applies
// to the whole file and only pcrc32 to the part.
func checksumMatches(trailer, data []byte) bool {
	sum := value(trailer, "pcrc32")
	if sum == "" && value(trailer, "part") == "" {
		sum = value(trailer, "crc32")
	}
	want, err := strconv.ParseUint(sum, 16, 32)
	return err != nil || uint32(want) == crc32.ChecksumIEEE(data) // no complaint without a checksum
}

func value(line []byte, field string) string {
	for _, item := range bytes.Fields(line) {
		if name, text, ok := bytes.Cut(item, []byte{'='}); ok && string(name) == field {
			return string(text)
		}
	}
	return ""
}

func number(line []byte, field string) int64 {
	n, _ := strconv.ParseInt(value(line, field), 10, 64)
	return n
}
