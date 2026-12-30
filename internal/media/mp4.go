package media

import "encoding/binary"

// probeMP4 reads the "moov" directory. If it is at the end of the file, the result
// stays empty, since too much would have to be downloaded for it.
func probeMP4(data []byte) (info Info) {
	eachBox(data, func(kind string, moov []byte) {
		if kind != "moov" {
			return
		}
		eachBox(moov, func(kind string, body []byte) {
			switch kind {
			case "mvhd":
				if scale, duration, _ := mp4Times(body); scale > 0 {
					info.Seconds = wholeSeconds(float64(duration) / float64(scale))
				}
			case "trak":
				info.addMP4(body)
			}
		})
	})
	return info
}

func (info *Info) addMP4(trak []byte) {
	be := binary.BigEndian
	var handler, codec string
	audio := Track{}
	width, height := 0, 0
	var visit func(kind string, body []byte)
	visit = func(kind string, body []byte) {
		switch kind {
		case "mdia", "minf", "stbl":
			eachBox(body, visit)
		case "tkhd":
			if n := len(body); n >= 8 { // the last two fields, fixed point 16.16
				width, height = int(be.Uint32(body[n-8:])>>16), int(be.Uint32(body[n-4:])>>16)
			}
		case "mdhd":
			if _, _, code := mp4Times(body); code != 0 { // three letters of five bits each
				audio.Language = language(string([]byte{byte(code>>10&31) + 0x60, byte(code>>5&31) + 0x60, byte(code&31) + 0x60}))
			}
		case "hdlr":
			if len(body) >= 12 {
				handler = string(body[8:12])
			}
		case "stsd":
			if len(body) >= 16 {
				codec = codecName(string(body[12:16]))
			}
			if len(body) >= 34 {
				audio.Channels = int(be.Uint16(body[32:]))
			}
		}
	}
	eachBox(trak, visit)
	switch {
	case handler == "vide" && info.Height == 0:
		info.Codec, info.Width, info.Height = codec, width, height
	case handler == "soun" && len(info.Audio) < maxTracks:
		audio.Codec = codec
		info.Audio = append(info.Audio, audio)
	}
}

// mp4Times reads time base, duration and the two bytes after them from mvhd or mdhd.
func mp4Times(body []byte) (scale uint32, duration uint64, next uint16) {
	be := binary.BigEndian
	switch {
	case len(body) >= 22 && body[0] == 0:
		return be.Uint32(body[12:]), uint64(be.Uint32(body[16:])), be.Uint16(body[20:])
	case len(body) >= 34 && body[0] == 1:
		return be.Uint32(body[20:]), be.Uint64(body[24:]), be.Uint16(body[32:])
	}
	return 0, 0, 0
}

func eachBox(data []byte, each func(kind string, body []byte)) {
	for len(data) >= 8 {
		size, header := uint64(binary.BigEndian.Uint32(data)), 8
		kind := string(data[4:8])
		if size == 1 && len(data) >= 16 {
			size, header = binary.BigEndian.Uint64(data[8:]), 16
		} else if size == 0 { // up to the end
			size = uint64(len(data))
		}
		if size < uint64(header) {
			return
		}
		end := min(size, uint64(len(data)))
		each(kind, data[header:end])
		data = data[end:]
	}
}
