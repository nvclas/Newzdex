package fakes

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"path"
	"strings"
	"time"
)

// Upload creates all posts of an upload in the usual yEnc style. The first part of
// each file has plausible content, the rest is empty.
func Upload(title string, files []string, parts int, age time.Duration) (posts []Post) {
	for i, file := range files {
		parts, size := parts, 0
		if path.Ext(file) == ".nfo" || path.Ext(file) == ".par2" && !strings.Contains(file, ".vol") {
			parts, size = 1, 2000
		}
		for part := 1; part <= parts; part++ {
			post := Post{Age: age, Size: size, Subject: subject(title, file, i+1, len(files), part, parts)}
			if part == 1 {
				post.Body = YEnc(file, sampleContent(file), 0, len(sampleContent(file)))
			}
			posts = append(posts, post)
		}
	}
	return posts
}

// UploadData spreads real data over posts of partSize bytes each.
func UploadData(title string, files map[string][]byte, order []string, partSize int) (posts []Post) {
	for i, name := range order {
		data := files[name]
		parts := (len(data) + partSize - 1) / partSize
		for part := range parts {
			start, end := part*partSize, min((part+1)*partSize, len(data))
			posts = append(posts, Post{Subject: subject(title, name, i+1, len(order), part+1, parts),
				Body: YEnc(name, data, start, end), Size: end - start})
		}
	}
	return posts
}

func subject(title, file string, number, count, part, parts int) string {
	if title != "" {
		title += " "
	}
	return fmt.Sprintf(`%s[%d/%d] - "%s" yEnc (%d/%d)`, title, number, count, file, part, parts)
}

// Volumes returns names like name.part1.rar to name.partN.rar.
func Volumes(name string, count int) (files []string) {
	for i := 1; i <= count; i++ {
		files = append(files, fmt.Sprintf("%s.part%d.rar", name, i))
	}
	return files
}

// YEnc encodes data[start:end] as an article.
func YEnc(name string, data []byte, start, end int) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "=ybegin part=1 line=128 size=%d name=%s\r\n=ypart begin=%d end=%d\r\n", len(data), name, start+1, end)
	column := 0
	for _, b := range data[start:end] {
		c := b + 42
		if c == 0 || c == '\n' || c == '\r' || c == '=' {
			out.WriteByte('=')
			c += 64
		}
		out.WriteByte(c)
		if column++; column == 128 {
			out.WriteString("\r\n")
			column = 0
		}
	}
	fmt.Fprintf(&out, "\r\n=yend size=%d part=1 pcrc32=%08x", end-start, crc32.ChecksumIEEE(data[start:end]))
	return out.Bytes()
}

func sampleContent(name string) []byte {
	base := strings.TrimSuffix(name, path.Ext(name))
	switch path.Ext(name) {
	case ".rar":
		return RAR(false, strings.TrimSuffix(base, path.Ext(base))+".bin")
	case ".nfo":
		return []byte("A short description\r\n")
	case ".exe":
		return []byte("MZ\x90\x00")
	case ".mkv":
		return []byte("\x1a\x45\xdf\xa3" + name)
	case ".epub", ".zip":
		return []byte("PK\x03\x04" + name)
	}
	return []byte("Content of " + name)
}

// Fill gives a file of an upload real content. It fits into the first article.
func Fill(posts []Post, file string, data []byte) []Post {
	for i := range posts {
		if strings.Contains(posts[i].Subject, `"`+file+`"`) {
			posts[i].Body = YEnc(file, data, 0, len(data))
			break
		}
	}
	return posts
}

// RAR builds a tiny archive in the RAR 5 format that consists of headers only.
func RAR(encrypted bool, files ...string) []byte {
	out := []byte("Rar!\x1a\x07\x01\x00")
	out = append(out, rarBlock([]byte{1, 0, 0})...) // main header
	for _, name := range files {
		extra := []byte{}
		if encrypted {
			extra = []byte{2, 1, 0} // length, type 1 = encrypted, version
		}
		block := []byte{2, 1, byte(len(extra)), 0, 100, 0, 0, 0, byte(len(name))}
		out = append(out, rarBlock(append(append(block, name...), extra...))...)
	}
	return append(out, rarBlock([]byte{5, 0, 0})...) // end block
}

// Content is a file with its data.
type Content struct {
	Name string
	Data []byte
}

// StoredRAR builds a RAR 5 archive in which the files are not compressed, as is
// common for films.
func StoredRAR(files ...Content) []byte {
	out := []byte("Rar!\x1a\x07\x01\x00")
	out = append(out, rarBlock([]byte{1, 0, 0})...)
	for _, file := range files {
		block := append([]byte{2, 2}, binary.AppendUvarint(nil, uint64(len(file.Data)))...) // file with data
		block = binary.AppendUvarint(append(block, 0), uint64(len(file.Data)))
		block = append(append(block, 0, 0, 0, byte(len(file.Name))), file.Name...)
		out = append(append(out, rarBlock(block)...), file.Data...)
	}
	return append(out, rarBlock([]byte{5, 0, 0})...)
}

// PAR2 builds the index of a PAR2 set that protects the files.
func PAR2(files ...Content) (out []byte) {
	for _, file := range files {
		whole, start := md5.Sum(file.Data), md5.Sum(file.Data[:min(len(file.Data), 16<<10)])
		id := md5.Sum(append(start[:], file.Name...))
		name := append([]byte(file.Name), make([]byte, (4-len(file.Name)%4)%4)...)
		body := bytes.Join([][]byte{make([]byte, 16), []byte("PAR 2.0\x00FileDesc"), id[:], whole[:], start[:],
			binary.LittleEndian.AppendUint64(nil, uint64(len(file.Data))), name}, nil)
		sum := md5.Sum(body)
		out = append(binary.LittleEndian.AppendUint64(append(out, "PAR2\x00PKT"...), uint64(32+len(body))), sum[:]...)
		out = append(out, body...)
	}
	return out
}

// MKV builds the header of a film with one video and several audio tracks.
func MKV(seconds, width, height int, languages ...string) []byte {
	element := func(id string, parts ...[]byte) []byte {
		body := bytes.Join(parts, nil)
		size := binary.BigEndian.AppendUint32(nil, uint32(len(body))|1<<28)
		return append(append([]byte(id), size...), body...)
	}
	number := func(id string, value int) []byte {
		return element(id, binary.BigEndian.AppendUint32(nil, uint32(value)))
	}
	tracks := [][]byte{element("\xae", number("\x83", 1), element("\x86", []byte("V_MPEG4/ISO/AVC")),
		element("\xe0", number("\xb0", width), number("\xba", height)))}
	for _, language := range languages {
		tracks = append(tracks, element("\xae", number("\x83", 2), element("\x86", []byte("A_AC3")),
			element("\x22\xb5\x9c", []byte(language)), element("\xe1", number("\x9f", 6))))
	}
	duration := element("\x44\x89", binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(seconds)*1000)))
	return append(element("\x1a\x45\xdf\xa3"), element("\x18\x53\x80\x67",
		element("\x15\x49\xa9\x66", duration), element("\x16\x54\xae\x6b", tracks...))...)
}

func rarBlock(content []byte) []byte {
	sized := append([]byte{byte(len(content))}, content...)
	return append(binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(sized)), sized...)
}
