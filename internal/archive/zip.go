package archive

import (
	"bytes"
	"encoding/binary"
)

// inspectZIP reads the entries at the start of the file, not the directory at its
// end.
func inspectZIP(data []byte) (report Report) {
	const fixed = 30
	le := binary.LittleEndian
	for len(data) >= fixed && bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		flags, packed, size := le.Uint16(data[6:]), int64(le.Uint32(data[18:])), int64(le.Uint32(data[22:]))
		name, extra := int(le.Uint16(data[26:])), int(le.Uint16(data[28:]))
		if fixed+name > len(data) {
			return report
		}
		report.Encrypted = report.Encrypted || flags&1 != 0
		content := data[min(fixed+name+extra, len(data)):]
		content = content[:min(int64(len(content)), packed)]
		if stored := le.Uint16(data[8:]) == 0; !stored || flags&1 != 0 {
			content = nil
		}
		if full := string(data[fixed : fixed+name]); full != "" && full[len(full)-1] != '/' {
			report.add(full, size, content)
		}
		next := int64(fixed+name+extra) + packed
		if flags&8 != 0 || next > int64(len(data)) { // the length only follows after the data
			return report
		}
		data = data[next:]
	}
	return report
}
