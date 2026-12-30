package nntp

import (
	"bytes"
	"net/mail"
	"strconv"
	"time"
)

// Article is the header line of a post.
type Article struct {
	Number    int64
	Subject   string
	Poster    string
	Date      int64
	MessageID string
	Size      int64
}

type dateCache struct {
	text  string
	stamp int64
}

func (d *dateCache) parse(raw []byte) int64 {
	if d.text != "" && string(raw) == d.text {
		return d.stamp
	}
	now := time.Now()
	stamp := now
	if t, err := mail.ParseDate(string(raw)); err == nil && t.Unix() > 0 && t.Before(now.Add(24*time.Hour)) {
		stamp = t
	}
	d.text, d.stamp = string(raw), stamp.Unix()
	return d.stamp
}

func parseOverview(line []byte, dates *dateCache) (a Article, ok bool) {
	var cols [7][]byte
	for i := range cols {
		var rest []byte
		var found bool
		cols[i], rest, found = bytes.Cut(line, []byte{'\t'})
		if !found && i < 6 {
			return a, false
		}
		line = rest
	}
	number, err := strconv.ParseInt(string(cols[0]), 10, 64)
	if err != nil {
		return a, false
	}
	id := bytes.Trim(cols[4], "<> ")
	if len(id) == 0 || bytes.ContainsAny(id, " <>\t") || !printable(id) {
		return a, false
	}
	size, _ := strconv.ParseInt(string(cols[6]), 10, 64)
	return Article{
		Number: number, Subject: decode(cols[1]), Poster: decode(cols[2]),
		Date: dates.parse(cols[3]), MessageID: string(id), Size: max(0, size),
	}, true
}

func printable(b []byte) bool {
	for _, c := range b {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}
