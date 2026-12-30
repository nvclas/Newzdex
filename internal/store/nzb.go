package store

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"newzdex/internal/parse"
)

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// WriteNZB writes the NZB file of a release.
func (s *Store) WriteNZB(out io.Writer, r Release) error {
	files, err := s.Files(r.ID)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(out, 64<<10)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
<head>
<meta type="title">%s</meta>
<meta type="category">%s</meta>
</head>
`, esc(r.Name), esc(parse.CategoryName(r.Category)))
	for _, f := range files {
		fmt.Fprintf(w, "<file poster=\"%s\" date=\"%d\" subject=\"%s\">\n<groups>\n", esc(r.Poster), f.Posted, esc(f.subject))
		for group := range strings.SplitSeq(f.groups, ",") {
			fmt.Fprintf(w, "<group>%s</group>\n", esc(group))
		}
		io.WriteString(w, "</groups>\n<segments>\n")
		segments, err := s.Segments(f)
		if err != nil {
			return err
		}
		for _, segment := range segments {
			fmt.Fprintf(w, "<segment bytes=\"%d\" number=\"%d\">%s</segment>\n", segment.Size, segment.Number, esc(segment.MessageID))
		}
		io.WriteString(w, "</segments>\n</file>\n")
	}
	io.WriteString(w, "</nzb>\n")
	return w.Flush()
}
