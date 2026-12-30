package media

import (
	"encoding/binary"
	"math"
)

// IDs from https://www.matroska.org/technical/elements.html
const (
	mkvSegment, mkvInfo, mkvTracks, mkvCluster           = 0x18538067, 0x1549A966, 0x1654AE6B, 0x1F43B675
	mkvScale, mkvDuration                                = 0x2AD7B1, 0x4489
	mkvTrack, mkvType, mkvCodec, mkvLanguage, mkvBCP47   = 0xAE, 0x83, 0x86, 0x22B59C, 0x22B59D
	mkvVideo, mkvWidth, mkvHeight, mkvAudio, mkvChannels = 0xE0, 0xB0, 0xBA, 0xE1, 0x9F
	mkvTypeVideo, mkvTypeAudio                           = 1, 2
)

func probeMatroska(data []byte) (info Info) {
	eachElement(data, func(id uint32, segment []byte) bool {
		if id != mkvSegment {
			return true
		}
		eachElement(segment, func(id uint32, body []byte) bool {
			switch id {
			case mkvInfo:
				info.Seconds = mkvSeconds(body)
			case mkvTracks:
				eachElement(body, func(id uint32, track []byte) bool {
					if id == mkvTrack {
						info.addMatroska(track)
					}
					return true
				})
			}
			return id != mkvCluster // video and audio start here
		})
		return false
	})
	return info
}

func mkvSeconds(body []byte) int {
	scale, duration := uint64(1_000_000), 0.0
	eachElement(body, func(id uint32, value []byte) bool {
		switch {
		case id == mkvScale:
			scale = integer(value)
		case id == mkvDuration && len(value) == 4:
			duration = float64(math.Float32frombits(binary.BigEndian.Uint32(value)))
		case id == mkvDuration && len(value) == 8:
			duration = math.Float64frombits(binary.BigEndian.Uint64(value))
		}
		return true
	})
	return wholeSeconds(duration * float64(scale) / 1e9)
}

// wholeSeconds rejects nonsensical runtimes such as NaN or more than a week.
func wholeSeconds(value float64) int {
	if value > 0 && value < 7*86400 {
		return int(value + 0.5)
	}
	return 0
}

func (info *Info) addMatroska(track []byte) {
	kind, codec, width, height := uint64(0), "", 0, 0
	audio := Track{Channels: 1}
	eachElement(track, func(id uint32, value []byte) bool {
		switch id {
		case mkvType:
			kind = integer(value)
		case mkvCodec:
			codec = codecName(string(value))
		case mkvLanguage, mkvBCP47: // without it the language stays unknown
			audio.Language = language(string(value))
		case mkvVideo, mkvAudio:
			eachElement(value, func(id uint32, value []byte) bool {
				switch id {
				case mkvWidth:
					width = int(uint32(integer(value)))
				case mkvHeight:
					height = int(uint32(integer(value)))
				case mkvChannels:
					audio.Channels = int(uint8(integer(value)))
				}
				return true
			})
		}
		return true
	})
	switch {
	case kind == mkvTypeVideo && info.Height == 0:
		info.Codec, info.Width, info.Height = codec, width, height
	case kind == mkvTypeAudio && len(info.Audio) < maxTracks:
		audio.Codec = codec
		info.Audio = append(info.Audio, audio)
	}
}

const maxTracks = 40

func integer(raw []byte) (value uint64) {
	for _, b := range raw[:min(len(raw), 8)] {
		value = value<<8 | uint64(b)
	}
	return value
}

// eachElement walks through the EBML elements of one level until each returns false.
// The last one may be cut off.
func eachElement(data []byte, each func(id uint32, body []byte) bool) {
	for len(data) > 0 {
		id, n := ebmlNumber(data, 4, true)
		if n == 0 {
			return
		}
		size, m := ebmlNumber(data[n:], 8, false)
		if m == 0 {
			return
		}
		data = data[n+m:]
		length := min(size, uint64(len(data)))
		if !each(uint32(id), data[:length]) {
			return
		}
		data = data[length:]
	}
}

// ebmlNumber reads a number whose length is given by the leading zeros of its first
// byte. IDs keep the marker, lengths do not.
func ebmlNumber(data []byte, longest int, keepMark bool) (value uint64, length int) {
	if len(data) == 0 {
		return 0, 0
	}
	mark := byte(0x80)
	for length = 1; length <= longest && data[0]&mark == 0; length++ {
		mark >>= 1
	}
	if length > longest || length > len(data) {
		return 0, 0
	}
	first := data[0]
	if !keepMark {
		first &^= mark
	}
	value = uint64(first)
	for _, b := range data[1:length] {
		value = value<<8 | uint64(b)
	}
	if !keepMark && value == 1<<(7*length)-1 { // length unknown: up to the end
		value = math.MaxUint64
	}
	return value, length
}
