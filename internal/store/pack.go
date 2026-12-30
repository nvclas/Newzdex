package store

import (
	"bytes"
	"cmp"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
)

// Segment is an article of a file.
type Segment struct {
	Number    int
	MessageID string
	Size      int64
}

// Reading headers has to be fast; what is packed once and for all may take longer.
var (
	quickly    = deflaters(flate.BestSpeed)
	thoroughly = deflaters(flate.BestCompression)
)

var inflaters = sync.Pool{New: func() any { return flate.NewReader(nil) }}

func deflaters(level int) *sync.Pool {
	return &sync.Pool{New: func() any { w, _ := flate.NewWriter(nil, level); return w }}
}

// byColumn is the first byte of a block that is sorted by columns. No deflated data
// begins like that, which tells it from the blocks of earlier versions.
const byColumn = 7

// pack bundles articles into a compressed block. Numbers, sizes and lengths only change
// a little from one article to the next, and the end of the message ID hardly ever. Kept
// apart from the random letters, they take next to no space.
func pack(with *sync.Pool, segments []Segment) []byte {
	segments = slices.SortedStableFunc(slices.Values(segments), func(a, b Segment) int { return cmp.Compare(a.Number, b.Number) })
	numbers := binary.AppendUvarint(nil, uint64(len(segments)))
	var sizes, lengths, domains, names []byte
	last, lastName, lastDomain := Segment{}, 0, ""
	for _, s := range segments {
		at := strings.LastIndexByte(s.MessageID, '@')
		if at < 0 {
			at = len(s.MessageID)
		}
		name, domain := s.MessageID[:at], s.MessageID[at:]
		numbers = binary.AppendVarint(numbers, int64(s.Number-last.Number))
		sizes = binary.AppendVarint(sizes, s.Size-last.Size)
		lengths = binary.AppendVarint(lengths, int64(len(name)-lastName))
		if domain == lastDomain {
			domains = append(domains, 0)
		} else {
			domains = append(binary.AppendUvarint(domains, uint64(len(domain)+1)), domain...)
		}
		names = append(names, name...)
		last, lastName, lastDomain = s, len(name), domain
	}
	out := bytes.NewBuffer([]byte{byColumn})
	w := with.Get().(*flate.Writer)
	defer with.Put(w)
	w.Reset(out)
	for _, column := range [][]byte{numbers, lengths, domains, sizes} {
		w.Write(column)
	}
	if len(segments) > 8 { // a new block with a code that suits the letters
		w.Flush()
	}
	w.Write(names)
	w.Close()
	return out.Bytes()
}

var errPack = errors.New("article list is damaged")

func unpack(data []byte) ([]Segment, error) {
	sorted := len(data) > 0 && data[0] == byColumn
	if sorted {
		data = data[1:]
	}
	inflater := inflaters.Get().(io.Reader)
	defer inflaters.Put(inflater)
	inflater.(flate.Resetter).Reset(bytes.NewReader(data), nil)
	raw, err := io.ReadAll(inflater)
	if err != nil {
		return nil, errPack
	}
	r := reader{rest: raw}
	var segments []Segment
	if sorted {
		segments = r.columns()
	} else {
		segments = r.rows()
	}
	if r.failed {
		return nil, errPack
	}
	return segments, nil
}

// reader takes apart what pack has put together. After an error it only returns zeros.
type reader struct {
	rest   []byte
	failed bool
}

func (r *reader) advance(n int) {
	if r.failed = r.failed || n <= 0; !r.failed {
		r.rest = r.rest[n:]
	}
}

func (r *reader) unsigned() uint64 {
	value, n := binary.Uvarint(r.rest)
	r.advance(n)
	return value
}

func (r *reader) signed() int64 {
	value, n := binary.Varint(r.rest)
	r.advance(n)
	return value
}

func (r *reader) text(length uint64) string {
	if r.failed = r.failed || length > uint64(len(r.rest)); r.failed {
		return ""
	}
	text := string(r.rest[:length])
	r.rest = r.rest[length:]
	return text
}

// rows reads the blocks of earlier versions, one article after the other.
func (r *reader) rows() (segments []Segment) {
	for len(r.rest) > 0 && !r.failed {
		number, size, length := r.unsigned(), r.unsigned(), r.unsigned()
		segments = append(segments, Segment{int(number), r.text(length), int64(size)})
	}
	return segments
}

func (r *reader) columns() []Segment {
	count := r.unsigned()
	if r.failed = r.failed || count > uint64(len(r.rest)); r.failed { // every article takes several bytes
		return nil
	}
	segments, lengths, domains := make([]Segment, count), make([]int64, count), make([]string, count)
	number, size, length, domain := int64(0), int64(0), int64(0), ""
	for i := range segments {
		number += r.signed()
		segments[i].Number = int(number)
	}
	for i := range lengths {
		length += r.signed()
		r.failed = r.failed || length < 0
		lengths[i] = length
	}
	for i := range domains {
		if n := r.unsigned(); n > 0 {
			domain = r.text(n - 1)
		}
		domains[i] = domain
	}
	for i := range segments {
		size += r.signed()
		segments[i].Size = size
	}
	for i := range segments {
		segments[i].MessageID = r.text(uint64(lengths[i])) + domains[i]
	}
	r.failed = r.failed || len(r.rest) > 0
	return segments
}

// Segments returns the articles of a file in their order.
func (s *Store) Segments(file File) (list []Segment, err error) {
	err = s.db.each(func(scan func(...any) error) error {
		var data []byte
		if err := scan(&data); err != nil {
			return err
		}
		part, err := unpack(data)
		list = append(list, part...)
		return err
	}, "SELECT data FROM packs WHERE file_id = ?", file.id)
	slices.SortFunc(list, func(a, b Segment) int { return cmp.Compare(a.Number, b.Number) })
	return list, err
}

// bitmap remembers which parts of a file are there already.
type bitmap []byte

func (b bitmap) has(number int) bool {
	return number/8 < len(b) && b[number/8]&(1<<(number%8)) != 0
}

// add tells whether the number is new.
func (b *bitmap) add(number int) bool {
	index, bit := number/8, byte(1)<<(number%8)
	if index >= len(*b) {
		*b = append(*b, make([]byte, index+1-len(*b))...)
	}
	if (*b)[index]&bit != 0 {
		return false
	}
	(*b)[index] |= bit
	return true
}
