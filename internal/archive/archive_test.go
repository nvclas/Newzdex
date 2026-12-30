package archive

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"slices"
	"testing"
	"time"
)

// The RAR samples come from the rarfile project (see LICENSE-rarfile), the others
// were made with py7zr and zipfile.
func TestRealArchives(t *testing.T) {
	cases := []struct {
		file      string
		names     []string
		encrypted bool
	}{
		{"rar3-comment-hpsw.rar", nil, true},
		{"rar3-subdirs.rar", []string{"sub/dir2/file2.txt", "sub/with space/long fn.txt", "sub/üȵĩöḋè/file.txt", "sub/dir1/file1.txt"}, false},
		{"rar5-dups.rar", []string{"stest1.txt", "stest2.txt", "stest3.txt", "stest4.txt", "stest5.txt", "stest6.txt", "stest7.txt", "stest8.txt", "stest9.txt"}, false},
		{"rar5-hpsw.rar", nil, true},
		{"rar5-psw.rar", []string{"stest1.txt", "stest2.txt"}, true},
		{"rar5-subdirs.rar", []string{"sub/dir2/file2.txt", "sub/with space/long fn.txt", "sub/üȵĩöḋè/file.txt", "sub/dir1/file1.txt"}, false},
		{"unicode.rar", []string{"уииоотивл.txt", "𝐀𝐁𝐁𝐂.txt"}, false},
		{"unicode2.rar", []string{"𝐀𝐁𝐁𝐂.txt", "уииоотивл.txt"}, false},
		{"plain.7z", []string{"in/Größe.txt", "in/leer.nfo", "in/sub/film.mkv"}, false},
		{"raw-header.7z", []string{"in/Größe.txt", "in/leer.nfo", "in/sub/film.mkv"}, false},
		{"password.7z", []string{"in/Größe.txt", "in/leer.nfo", "in/sub/film.mkv"}, true},
		{"hidden.7z", nil, true},
		{"plain.zip", []string{"in/Größe.txt", "in/sub/film.mkv"}, false},
	}
	for _, c := range cases {
		report := inspectFile(t, c.file)
		var names []string
		for _, f := range report.Files {
			names = append(names, f.Name)
		}
		if report.Encrypted != c.encrypted || report.Damaged {
			t.Errorf("%s: %+v", c.file, report)
		}
		for _, want := range c.names {
			if !slices.Contains(names, want) {
				t.Errorf("%s: %q is missing in %q", c.file, want, names)
			}
		}
	}
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func inspectFile(t *testing.T, name string) Report {
	t.Helper()
	data := read(t, name)
	report, err := Inspect(data, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return report
}

func TestDamagedHeadersAreNoticed(t *testing.T) {
	for name, position := range map[string]int{"rar5-subdirs.rar": 20, "rar3-subdirs.rar": 30, "plain.7z": 14} {
		data := read(t, name)
		data[position] ^= 0xff
		if report, err := Inspect(data, bytes.NewReader(data)); err != nil || !report.Damaged {
			t.Errorf("%s: %+v %v", name, report, err)
		}
	}
}

// release.par2 was made with par2cmdline.
func TestPAR2NamesProtectedFiles(t *testing.T) {
	data := read(t, "release.par2")
	const name = "Big.Buck.Bunny.2008.1080p.WEB-DL.H.264-BLENDER.part1.rar"
	files := ReadPAR2(data)
	nfo := Protected{"Käse & Übersicht.nfo", 2, Fingerprint([]byte("x\n"), 2)}
	if len(files) != 4 || !slices.Contains(files, Protected{name, 3001, "0202dd5a761f1d7afa940ed33d951b7e:3001"}) || !slices.Contains(files, nfo) {
		t.Errorf("%+v", files)
	}
	data[bytes.Index(data, []byte(name))] ^= 1 // the checksum of the entry no longer matches
	if files := ReadPAR2(data); len(files) != 3 {
		t.Errorf("damaged entry accepted: %+v", files)
	}
}

func TestUncompressedFilesCanBeReadInPlace(t *testing.T) {
	var zipped bytes.Buffer
	w := zip.NewWriter(&zipped)
	out, _ := w.CreateRaw(&zip.FileHeader{Name: "sub/dir1/file1.txt", CompressedSize64: 6, UncompressedSize64: 6})
	out.Write([]byte("file1\n"))
	w.Close()
	for name, data := range map[string][]byte{"zip": zipped.Bytes(), "rar4": read(t, "rar3-subdirs.rar"), "rar5": read(t, "rar5-subdirs.rar")} {
		report, err := Inspect(data, bytes.NewReader(data))
		i := slices.IndexFunc(report.Files, func(e Entry) bool { return e.Name == "sub/dir1/file1.txt" })
		if err != nil || i < 0 || string(report.Files[i].Data()) != "file1\n" {
			t.Errorf("%s: %+v %v", name, report, err)
		}
	}
	for _, file := range inspectFile(t, "rar5-psw.rar").Files {
		if len(file.Data()) != 0 {
			t.Errorf("%s is encrypted", file.Name)
		}
	}
}

func TestDetect(t *testing.T) {
	cases := map[string]Type{"Rar!\x1a\x07\x00": RAR, "MZ\x90": Program, "\x1a\x45\xdf\xa3": Media,
		"\x00\x00\x00\x20ftypisom": Media, "Hello": Unknown, "": Unknown}
	for start, want := range cases {
		if got := Detect([]byte(start)); got != want {
			t.Errorf("%q: %s", start, got)
		}
	}
}

// Crafted archives must neither crash nor hang the indexer. Their checksums are
// correct, otherwise the dangerous fields would never be reached.
func TestCraftedArchivesAreHarmless(t *testing.T) {
	le := binary.LittleEndian
	file := make([]byte, 44) // RAR 4: packed size with the top bit set
	file[2], file[25] = rar4File, rar4Stored
	le.PutUint16(file[3:], rar4LongBlock|rar4LargeFile)
	le.PutUint16(file[5:], uint16(len(file)))
	le.PutUint16(file[26:], 4)
	le.PutUint32(file[32:], 1<<31)
	copy(file[40:], "film")
	le.PutUint16(file, uint16(crc32.ChecksumIEEE(file[2:])))

	seven := func(directory []byte) []byte {
		start := make([]byte, 32)
		copy(start, "7z\xbc\xaf\x27\x1c")
		le.PutUint64(start[20:], uint64(len(directory)))
		le.PutUint32(start[28:], crc32.ChecksumIEEE(directory))
		le.PutUint32(start[8:], crc32.ChecksumIEEE(start[12:32]))
		return append(start, directory...)
	}
	// A packed directory, uncompressed at the given position
	packed := func(position []byte, size byte) []byte {
		return slices.Concat([]byte{sevenEncodedHeader, sevenPack}, position, []byte{1, sevenSize, size, sevenEnd,
			sevenUnpack, sevenFolder, 1, 0, 1, 1, 0, sevenUnpackSize, size, sevenEnd, sevenEnd})
	}
	itself := packed([]byte{0}, 0)
	itself = packed([]byte{0}, byte(len(itself)))
	negative := packed([]byte{0xff, 0, 0, 0, 0, 0, 0, 0, 0x80}, 40)

	for name, data := range map[string][]byte{"negative size": append([]byte(rar4Magic), file...),
		"directory refers to itself": seven(itself), "negative position": seven(negative)} {
		done := make(chan Report, 1)
		go func() {
			report, _ := Inspect(data, strictReader(data))
			done <- report
		}()
		select {
		case report := <-done:
			if !report.Damaged {
				t.Errorf("%s: %+v", name, report)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: hangs", name)
		}
	}
}

// strictReader fails at a negative position, as reading across many articles does.
type strictReader []byte

func (r strictReader) ReadAt(p []byte, offset int64) (int, error) {
	return copy(p, r[offset:]), nil
}

func FuzzInspect(f *testing.F) {
	entries, _ := os.ReadDir("testdata")
	for _, entry := range entries {
		if data, err := os.ReadFile("testdata/" + entry.Name()); err == nil && !entry.IsDir() {
			f.Add(data)
		}
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		Inspect(data, bytes.NewReader(data))
		ReadPAR2(data)
		readDirectory(data) // otherwise the fuzzer would never get past the checksum of 7z
	})
}
