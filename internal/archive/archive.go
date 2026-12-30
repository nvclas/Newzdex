// Package archive looks into archives without unpacking them: file lists and
// password protection are in the headers.
package archive

import (
	"bytes"
	"errors"
	"io"
)

const maxEntries = 1000

// Entry is a file in an archive. Size is 0 if it is not known.
type Entry struct {
	Name string
	Size int64
	data []byte
}

// Data is the start of the file, provided it lies uncompressed and unencrypted in
// the first piece of the archive. For films that is the rule.
func (e Entry) Data() []byte { return e.data }

// Report describes what is in an archive.
type Report struct {
	Files     []Entry
	Encrypted bool // content or even the file list is protected with a password
	Damaged   bool // headers are damaged
}

var (
	// ErrNotAnArchive means: nothing to look into, but not an error either.
	ErrNotAnArchive = errors.New("not a known archive")
	// ErrUnsupported means: the archive may be fine, but cannot be read here.
	ErrUnsupported = errors.New("unknown compression")
)

// Type is the kind of a file, recognized by its content.
type Type string

const (
	Unknown  Type = ""
	RAR      Type = "rar"
	SevenZip Type = "7z"
	ZIP      Type = "zip"
	PAR2     Type = "par2"
	Program  Type = "program"
	Media    Type = "media"
	Document Type = "document"
)

var signatures = []struct {
	offset int
	magic  string
	kind   Type
}{
	{0, "Rar!\x1a\x07", RAR}, {0, "7z\xbc\xaf\x27\x1c", SevenZip}, {0, "PK\x03\x04", ZIP}, {0, "PAR2\x00PKT", PAR2},
	{0, "MZ", Program}, {0, "\x7fELF", Program},
	{0, "\x1a\x45\xdf\xa3", Media}, {4, "ftyp", Media}, {0, "RIFF", Media}, {0, "ID3", Media}, {0, "\xff\xfb", Media},
	{0, "fLaC", Media}, {0, "OggS", Media}, {0, "\x30\x26\xb2\x75", Media}, {0, "\x00\x00\x01\xba", Media}, {0, "G\x40", Media},
	{0, "%PDF", Document},
}

// Detect recognizes the kind of a file by its first bytes. File names lie, the start
// of a file rarely does.
func Detect(start []byte) Type {
	for _, s := range signatures {
		if len(start) >= s.offset+len(s.magic) && string(start[s.offset:s.offset+len(s.magic)]) == s.magic {
			return s.kind
		}
	}
	return Unknown
}

// Inspect reads the headers of an archive. start is the beginning of the file;
// through whole, 7z fetches its directory from the end.
func Inspect(start []byte, whole io.ReaderAt) (Report, error) {
	switch Detect(start) {
	case RAR:
		if bytes.HasPrefix(start, []byte(rar5Magic)) {
			return inspectRAR5(start), nil
		}
		return inspectRAR4(start), nil
	case ZIP:
		return inspectZIP(start), nil
	case SevenZip:
		return inspect7z(whole)
	}
	return Report{}, ErrNotAnArchive
}
