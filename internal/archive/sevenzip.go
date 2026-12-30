package archive

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"unicode/utf16"

	"github.com/ulikunitz/xz/lzma"
)

// Format: https://github.com/ip7z/7zip/blob/main/DOC/7zFormat.txt

const (
	sevenHeader, sevenMainStreams, sevenFiles, sevenPack, sevenUnpack, sevenSubStreams = 0x01, 0x04, 0x05, 0x06, 0x07, 0x08
	sevenEnd, sevenSize, sevenCRC, sevenFolder, sevenUnpackSize, sevenStreamCount      = 0x00, 0x09, 0x0a, 0x0b, 0x0c, 0x0d
	sevenNames, sevenEncodedHeader                                                     = 0x11, 0x17

	maxDirectory = 16 << 20
	maxNesting   = 4       // a packed directory is common, but it must not point to itself
	farthest     = 1 << 50 // position in the file
)

var (
	coderAES   = []byte{0x06, 0xf1, 0x07, 0x01}
	coderLZMA  = []byte{0x03, 0x01, 0x01}
	coderLZMA2 = []byte{0x21}
)

func inspect7z(whole io.ReaderAt) (report Report, err error) {
	start := make([]byte, 32)
	if _, err := whole.ReadAt(start, 0); err != nil {
		return report, err
	}
	le := binary.LittleEndian
	offset, size, checksum := le.Uint64(start[12:]), le.Uint64(start[20:]), le.Uint32(start[28:])
	if crc32.ChecksumIEEE(start[12:32]) != le.Uint32(start[8:]) || size == 0 || size > maxDirectory || offset > farthest {
		return Report{Damaged: true}, nil
	}
	directory := make([]byte, size)
	if _, err := whole.ReadAt(directory, 32+int64(offset)); err != nil {
		return report, err
	}
	if crc32.ChecksumIEEE(directory) != checksum {
		return Report{Damaged: true}, nil
	}

	for depth := 0; len(directory) > 0 && directory[0] == sevenEncodedHeader; depth++ {
		if depth == maxNesting {
			return Report{Damaged: true}, nil
		}
		c := sevenCursor{cursor: cursor{data: directory, pos: 1}}
		streams := c.streams()
		if c.failed || len(streams.packSizes) == 0 || len(streams.unpackSizes) == 0 {
			return Report{Damaged: true}, nil
		}
		if streams.encrypted { // even the file list is encrypted
			return Report{Encrypted: true}, nil
		}
		packedSize, unpackedSize := streams.packSizes[0], streams.unpackSizes[len(streams.unpackSizes)-1]
		if packedSize > maxDirectory || unpackedSize > maxDirectory || streams.packPosition > farthest {
			return Report{Damaged: true}, nil
		}
		packed := make([]byte, packedSize)
		if _, err := whole.ReadAt(packed, 32+int64(streams.packPosition)); err != nil {
			return report, err
		}
		directory, err = streams.unpack(packed, unpackedSize)
		if errors.Is(err, ErrUnsupported) {
			return report, err
		} else if err != nil {
			return Report{Damaged: true}, nil
		}
	}
	return readDirectory(directory), nil
}

func readDirectory(directory []byte) (report Report) {
	c := sevenCursor{cursor: cursor{data: directory}}
	if c.byte() != sevenHeader {
		return Report{Damaged: true}
	}
	for !c.failed {
		switch c.byte() {
		case sevenMainStreams:
			report.Encrypted = c.streams().encrypted
		case sevenFiles:
			for _, name := range c.names() {
				report.add(name, 0, nil)
			}
			report.Damaged = c.failed
			return report
		case sevenEnd:
			return report
		default:
			c.failed = true
		}
	}
	report.Damaged = true
	return report
}

type sevenStreams struct {
	packPosition uint64
	packSizes    []uint64
	unpackSizes  []uint64
	coder, props []byte
	encrypted    bool
}

func (s sevenStreams) unpack(packed []byte, size uint64) ([]byte, error) {
	var reader io.Reader
	var err error
	switch {
	case bytes.Equal(s.coder, []byte{0}): // uncompressed
		reader = bytes.NewReader(packed)
	case bytes.Equal(s.coder, coderLZMA) && len(s.props) == 5:
		header := binary.LittleEndian.AppendUint64(bytes.Clone(s.props), size)
		reader, err = lzma.NewReader(io.MultiReader(bytes.NewReader(header), bytes.NewReader(packed)))
	case bytes.Equal(s.coder, coderLZMA2):
		reader, err = lzma.Reader2Config{DictCap: maxDirectory}.NewReader2(bytes.NewReader(packed))
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	unpacked := make([]byte, size)
	_, err = io.ReadFull(reader, unpacked)
	return unpacked, err
}

type sevenCursor struct {
	cursor
	counted int
}

// number reads an integer the way 7z writes it: the leading ones of the first byte
// tell how many bytes follow.
func (c *sevenCursor) number() (value uint64) {
	first := c.byte()
	mask := byte(0x80)
	for i := range 8 {
		if first&mask == 0 {
			return value | uint64(first&(mask-1))<<(8*i)
		}
		value |= uint64(c.byte()) << (8 * i)
		mask >>= 1
	}
	return value
}

// count reads a number of items. All of them together cannot exceed the size of the
// data; only forgeries meant to use up memory claim more.
func (c *sevenCursor) count() int {
	n := c.number()
	if n > uint64(len(c.data)-c.counted) {
		c.failed = true
		return 0
	}
	c.counted += int(n)
	return int(n)
}

func (c *sevenCursor) streams() (s sevenStreams) {
	folders := []int{} // data streams per folder
	for !c.failed {
		switch c.byte() {
		case sevenEnd:
			return s
		case sevenPack:
			s.packPosition = c.number()
			c.packInfo(&s, c.count())
		case sevenUnpack:
			folders = c.unpackInfo(&s)
		case sevenSubStreams:
			c.subStreams(folders)
		default:
			c.failed = true
		}
	}
	return s
}

func (c *sevenCursor) packInfo(s *sevenStreams, count int) {
	for !c.failed {
		switch c.byte() {
		case sevenEnd:
			return
		case sevenSize:
			for range count {
				s.packSizes = append(s.packSizes, c.number())
			}
		case sevenCRC:
			c.digests(count)
		default:
			c.failed = true
		}
	}
}

// unpackInfo reads the folders and returns for each whether its checksum is known (1/0).
func (c *sevenCursor) unpackInfo(s *sevenStreams) (known []int) {
	var outputs []int
	for !c.failed {
		switch c.byte() {
		case sevenEnd:
			return known
		case sevenFolder:
			outputs = make([]int, c.count())
			known = make([]int, len(outputs))
			if c.byte() != 0 { // external data has never been in use
				c.failed = true
				return nil
			}
			for i := range outputs {
				outputs[i] = c.folder(s)
			}
		case sevenUnpackSize:
			for _, count := range outputs {
				for range count {
					s.unpackSizes = append(s.unpackSizes, c.number())
				}
			}
		case sevenCRC:
			known = c.digests(len(outputs))
		default:
			c.failed = true
		}
	}
	return nil
}

func (c *sevenCursor) folder(s *sevenStreams) (outputs int) {
	inputs := 0
	for range c.count() {
		flags := c.byte()
		id := c.bytes(int(flags & 0x0f))
		in, out := 1, 1
		if flags&0x10 != 0 {
			in, out = c.count(), c.count()
		}
		inputs, outputs = inputs+in, outputs+out
		var props []byte
		if flags&0x20 != 0 {
			props = c.bytes(c.count())
		}
		s.encrypted = s.encrypted || bytes.Equal(id, coderAES)
		s.coder, s.props = id, props
	}
	pairs := max(0, outputs-1)
	for range pairs {
		c.number()
		c.number()
	}
	if packed := inputs - pairs; packed > 1 {
		for range packed {
			c.number()
		}
	}
	return outputs
}

func (c *sevenCursor) subStreams(known []int) {
	counts := make([]int, len(known))
	for i := range counts {
		counts[i] = 1
	}
	for !c.failed {
		switch c.byte() {
		case sevenEnd:
			return
		case sevenStreamCount:
			for i := range counts {
				counts[i] = c.count()
			}
		case sevenSize:
			for _, n := range counts {
				for range n - 1 {
					c.number()
				}
			}
		case sevenCRC:
			missing := 0
			for i, n := range counts {
				if n != 1 || known[i] == 0 {
					missing += n
				}
			}
			c.digests(missing)
		default:
			c.failed = true
		}
	}
}

func (c *sevenCursor) digests(count int) (known []int) {
	known = make([]int, count)
	all := c.byte() != 0
	bits := []byte(nil)
	if !all {
		bits = c.bytes((count + 7) / 8)
	}
	for i := range known {
		if all || i/8 < len(bits) && bits[i/8]&(0x80>>(i%8)) != 0 {
			known[i] = 1
			c.bytes(4)
		}
	}
	return known
}

func (c *sevenCursor) names() (names []string) {
	c.number() // number of files
	for !c.failed {
		kind := c.byte()
		if kind == sevenEnd {
			return nil
		}
		property := c.bytes(c.count())
		if kind != sevenNames || len(property) == 0 {
			continue
		}
		var name []uint16
		for raw := property[1:]; len(raw) >= 2; raw = raw[2:] {
			if unit := binary.LittleEndian.Uint16(raw); unit != 0 {
				name = append(name, unit)
			} else {
				names, name = append(names, string(utf16.Decode(name))), nil
			}
		}
		return names
	}
	return nil
}
