// Package media reads runtime, picture size and audio tracks from the start of a
// media file. File names promise a lot, the headers show what is really there.
package media

import (
	"bytes"
	"strings"
)

// Info describes a media file. What is not known is 0 or empty.
type Info struct {
	Seconds int     `json:"seconds"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Codec   string  `json:"codec"`
	Audio   []Track `json:"audio"`
}

// Track is an audio track. Language is an ISO 639 code as found in the file.
type Track struct {
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Language string `json:"language"`
}

// Probe examines the first kilobytes. ok is false if nothing can be recognized.
func Probe(start []byte) (info Info, ok bool) {
	switch {
	case bytes.HasPrefix(start, []byte("\x1a\x45\xdf\xa3")):
		info = probeMatroska(start)
	case len(start) >= 8 && string(start[4:8]) == "ftyp":
		info = probeMP4(start)
	}
	return info, info.Seconds > 0 || info.Height > 0 || len(info.Audio) > 0
}

// codecs translates the IDs used by Matroska and MP4; the longest match comes first.
var codecs = []struct{ id, name string }{
	{"V_MPEG4/ISO/AVC", "H.264"}, {"avc", "H.264"}, {"V_MPEGH/ISO/HEVC", "H.265"}, {"hvc", "H.265"}, {"hev", "H.265"},
	{"V_AV1", "AV1"}, {"av01", "AV1"}, {"V_VP9", "VP9"}, {"vp09", "VP9"}, {"V_MPEG4/ISO/", "XviD"}, {"V_MPEG2", "MPEG-2"},
	{"A_EAC3", "E-AC-3"}, {"ec-3", "E-AC-3"}, {"A_AC3", "AC-3"}, {"ac-3", "AC-3"}, {"A_DTS", "DTS"}, {"dts", "DTS"},
	{"A_TRUEHD", "TrueHD"}, {"A_AAC", "AAC"}, {"mp4a", "AAC"}, {"A_FLAC", "FLAC"}, {"fLaC", "FLAC"},
	{"A_OPUS", "Opus"}, {"Opus", "Opus"}, {"A_MPEG/L3", "MP3"}, {"A_PCM", "PCM"}, {"A_VORBIS", "Vorbis"},
}

func codecName(id string) string {
	for _, c := range codecs {
		if strings.HasPrefix(id, c.id) {
			return c.name
		}
	}
	return ""
}

// language drops everything that cannot be part of a code such as "ger" or "de-DE". In
// damaged files there may be anything, even characters the database cannot read in JSON.
func language(code string) string {
	code = strings.Map(func(r rune) rune {
		if r == '-' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			return r
		}
		return -1
	}, code)
	if code == "und" || code == "mul" || code == "zxx" {
		return ""
	}
	return code
}
