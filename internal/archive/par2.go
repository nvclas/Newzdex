package archive

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	par2Magic      = "PAR2\x00PKT"
	par2Header     = 64
	par2Descriptor = "PAR 2.0\x00FileDesc"
)

// Protected is a file that a PAR2 set protects.
type Protected struct {
	Name        string
	Size        int64
	Fingerprint string
}

// HasRecovery tells whether a PAR2 file contains recovery data as well.
func HasRecovery(data []byte) bool { return bytes.Contains(data, []byte("PAR 2.0\x00RecvSlic")) }

// PAR2 keeps a separate checksum for this first part of a file.
const fingerprinted = 16 << 10

// Fingerprint identifies a file by its start and size, whatever its name. PAR2
// contains the same values, so the two can be compared. If start is too short, the
// result is empty.
func Fingerprint(start []byte, size int64) string {
	if int64(len(start)) < min(size, fingerprinted) || size <= 0 {
		return ""
	}
	return fingerprint(md5.Sum(start[:min(len(start), fingerprinted)]), uint64(size))
}

func fingerprint(sum [md5.Size]byte, size uint64) string {
	return fmt.Sprintf("%x:%d", sum, size)
}

// ReadPAR2 returns the protected files. The real names are found there, even if the
// upload itself only has random ones.
func ReadPAR2(data []byte) (files []Protected) {
	le, seen := binary.LittleEndian, map[string]bool{}
	for {
		start := bytes.Index(data, []byte(par2Magic))
		if start < 0 || len(data)-start < par2Header {
			return files
		}
		data = data[start:]
		length := le.Uint64(data[8:])
		if length < par2Header || length > uint64(len(data)) { // the rest is in the next article
			data = data[len(par2Magic):]
			continue
		}
		packet := data[:length]
		data = data[length:]
		if md5.Sum(packet[32:]) != [16]byte(packet[16:32]) || string(packet[48:par2Header]) != par2Descriptor || length < par2Header+56 {
			continue
		}
		body := packet[par2Header:]
		id, size := string(body[:16]), le.Uint64(body[48:])
		name := strings.ToValidUTF8(string(bytes.TrimRight(body[56:], "\x00")), string(utf8.RuneError))
		if !seen[id] && name != "" && size < 1<<62 && len(files) < maxEntries {
			seen[id] = true
			files = append(files, Protected{strings.ReplaceAll(name, "\\", "/"), int64(size), fingerprint([md5.Size]byte(body[32:48]), size)})
		}
	}
}
