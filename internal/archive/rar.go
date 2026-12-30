package archive

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	rar4Magic = "Rar!\x1a\x07\x00"
	rar5Magic = "Rar!\x1a\x07\x01\x00"
)

// ───────────── RAR 1.5 to 4 ─────────────

const (
	rar4Main, rar4File, rar4End = 0x73, 0x74, 0x7b
	rar4LongBlock               = 0x8000
	rar4HeadersEncrypted        = 0x0080
	rar4FileEncrypted           = 0x0004
	rar4Continued               = 0x0001 // continued from the previous volume
	rar4Stored                  = 0x30
	rar4LargeFile               = 0x0100
	rar4UnicodeName             = 0x0200
	rar4Directory               = 0x00e0
	rar4FixedFileHeaderLen      = 32
)

func inspectRAR4(data []byte) (report Report) {
	le := binary.LittleEndian
	data, ok := bytes.CutPrefix(data, []byte(rar4Magic))
	if !ok {
		return Report{Damaged: true}
	}
	for len(data) >= 7 {
		checksum, kind, flags, size := le.Uint16(data), data[2], le.Uint16(data[3:]), int(le.Uint16(data[5:]))
		if size < 7 {
			report.Damaged = true
			return report
		}
		if size > len(data) {
			return report // the rest is in the next article
		}
		header := data[:size]
		if (kind == rar4Main || kind == rar4File) && uint16(crc32.ChecksumIEEE(header[2:])) != checksum {
			report.Damaged = true
			return report
		}
		content := int64(0)
		switch {
		case kind == rar4End: // anything may follow after this
			return report
		case kind == rar4Main && flags&rar4HeadersEncrypted != 0:
			report.Encrypted = true
			return report
		case kind == rar4File && size >= rar4FixedFileHeaderLen:
			content = readRAR4File(&report, header, flags, data[size:])
		case flags&rar4LongBlock != 0 && size >= 11:
			content = int64(le.Uint32(header[7:]))
		}
		if content < 0 || int64(size)+content > int64(len(data)) {
			return report
		}
		data = data[int64(size)+content:]
	}
	return report
}

// readRAR4File takes over an entry and returns the length of the packed data.
func readRAR4File(report *Report, header []byte, flags uint16, content []byte) int64 {
	le := binary.LittleEndian
	packed, unpacked := int64(le.Uint32(header[7:])), int64(le.Uint32(header[11:]))
	nameLength, start := int(le.Uint16(header[26:])), rar4FixedFileHeaderLen
	if flags&rar4LargeFile != 0 && len(header) >= start+8 {
		packed |= int64(le.Uint32(header[start:])) << 32
		unpacked |= int64(le.Uint32(header[start+4:])) << 32
		start += 8
	}
	if packed < 0 || start+nameLength > len(header) {
		report.Damaged = true
		return packed
	}
	report.Encrypted = report.Encrypted || flags&rar4FileEncrypted != 0
	if header[25] != rar4Stored || flags&(rar4FileEncrypted|rar4Continued) != 0 {
		content = nil
	}
	if flags&rar4Directory != rar4Directory {
		report.add(rar4Name(header[start:start+nameLength], flags), unpacked, content[:min(int64(len(content)), packed)])
	}
	return packed
}

func rar4Name(raw []byte, flags uint16) string {
	plain, encoded, split := bytes.Cut(raw, []byte{0})
	if flags&rar4UnicodeName != 0 && split {
		return decodeRAR4Unicode(plain, encoded)
	}
	return string(plain)
}

// decodeRAR4Unicode puts a name together from its ASCII version and the deviations
// from it, which is how RAR 3 saves space on Unicode names.
func decodeRAR4Unicode(plain, encoded []byte) string {
	if len(encoded) == 0 {
		return string(plain)
	}
	high, encoded := uint16(encoded[0])<<8, encoded[1:]
	var units []uint16
	next := func() (b byte) {
		if len(encoded) > 0 {
			b, encoded = encoded[0], encoded[1:]
		}
		return b
	}
	for len(encoded) > 0 {
		flags := next()
		for shift := 6; shift >= 0 && len(encoded) > 0; shift -= 2 {
			switch flags >> shift & 3 {
			case 0:
				units = append(units, uint16(next()))
			case 1:
				units = append(units, uint16(next())|high)
			case 2:
				low := uint16(next())
				units = append(units, low|uint16(next())<<8)
			case 3:
				length := next()
				correction, top := byte(0), uint16(0)
				if length&0x80 != 0 {
					correction, top = next(), high
				}
				for range int(length&0x7f) + 2 {
					if len(units) >= len(plain) {
						break
					}
					units = append(units, uint16(plain[len(units)]+correction)|top)
				}
			}
		}
	}
	return string(utf16.Decode(units))
}

// ───────────── RAR 5 ─────────────

const (
	rar5File, rar5Encryption, rar5End = 2, 4, 5
	rar5HasExtra, rar5HasData         = 1, 2
	rar5Continued                     = 8 // continued from the previous volume
	rar5IsDirectory                   = 1
	rar5HasTime, rar5HasChecksum      = 2, 4
	rar5EncryptionRecord              = 1
)

func inspectRAR5(data []byte) (report Report) {
	for data = data[len(rar5Magic):]; len(data) > 5; {
		checksum := binary.LittleEndian.Uint32(data)
		size := cursor{data: data[4:]}
		length := size.number()
		end := 4 + size.pos + int(length)
		if size.failed || length == 0 || length > 2<<20 {
			report.Damaged = true
			return report
		}
		if end > len(data) {
			return report // the rest is in the next article
		}
		if crc32.ChecksumIEEE(data[4:end]) != checksum {
			report.Damaged = true
			return report
		}
		content, stop := readRAR5Block(&report, data[4+size.pos:end], data[end:])
		if stop || content > uint64(len(data)-end) {
			return report
		}
		data = data[end+int(content):]
	}
	return report
}

func readRAR5Block(report *Report, header, following []byte) (content uint64, stop bool) {
	c := cursor{data: header}
	kind, flags := c.number(), c.number()
	extra := uint64(0)
	if flags&rar5HasExtra != 0 {
		extra = c.number()
	}
	if flags&rar5HasData != 0 {
		content = c.number()
	}
	switch kind {
	case rar5End: // anything may follow after this
		return 0, true
	case rar5Encryption:
		report.Encrypted = true
		return 0, true
	case rar5File:
		fileFlags, size := c.number(), c.number()
		c.number() // attributes
		if fileFlags&rar5HasTime != 0 {
			c.bytes(4)
		}
		if fileFlags&rar5HasChecksum != 0 {
			c.bytes(4)
		}
		method := c.number() >> 7 & 7
		c.number() // operating system
		name := c.bytes(int(min(c.number(), uint64(len(header)))))
		if c.failed || extra > uint64(len(header)) {
			report.Damaged = true
			return content, true
		}
		encrypted := rar5FileEncrypted(header[uint64(len(header))-extra:])
		report.Encrypted = report.Encrypted || encrypted
		if method != 0 || encrypted || flags&rar5Continued != 0 {
			following = nil
		}
		if fileFlags&rar5IsDirectory == 0 {
			report.add(string(name), int64(size), following[:min(uint64(len(following)), content)])
		}
	}
	return content, false
}

func rar5FileEncrypted(extra []byte) bool {
	for c := (cursor{data: extra}); c.pos < len(extra); {
		record := cursor{data: c.bytes(int(min(c.number(), uint64(len(extra)))))}
		if c.failed {
			return false
		}
		if record.number() == rar5EncryptionRecord && !record.failed {
			return true
		}
	}
	return false
}

func (r *Report) add(name string, size int64, data []byte) {
	name = strings.ReplaceAll(strings.ToValidUTF8(name, string(utf8.RuneError)), "\\", "/")
	if name != "" && len(r.Files) < maxEntries {
		r.Files = append(r.Files, Entry{name, max(0, size), data})
	}
}

// cursor reads one field after another; after an error it only returns zeros.
type cursor struct {
	data   []byte
	pos    int
	failed bool
}

func (c *cursor) bytes(n int) []byte {
	if c.failed || n < 0 || n > len(c.data)-c.pos {
		c.failed = true
		return nil
	}
	c.pos += n
	return c.data[c.pos-n : c.pos]
}

func (c *cursor) byte() byte {
	if b := c.bytes(1); b != nil {
		return b[0]
	}
	return 0
}

// number reads an integer of variable length: 7 bits per byte, lowest first.
func (c *cursor) number() (value uint64) {
	for shift := 0; shift < 70; shift += 7 {
		b := c.byte()
		value |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return value
		}
	}
	c.failed = true
	return 0
}
