package store

import (
	"github.com/lib/pq"

	"newzdex/internal/nntp"
	"newzdex/internal/parse"
)

// Some posters mix up the counters in the subject: `film.part07.rar [123/683] yEnc (7/58)`
// is article 123 of 683 of file 7 of 58. Taken literally, every article would be a file
// of its own of which almost everything is missing. A single header does not show it, but
// several together do: a file has one place among the files. If the same file name turns
// up in several places, always with the same article number, it is the other way round.
// Names like "x7Yq.rar" could also stand for a whole upload, they take more places.

const (
	enoughTurned = 3
	enoughSame   = 20
	maxMixed     = 10_000 // posters to remember
)

// habit is the way in which somebody writes subjects.
func habit(poster string, part parse.Part) string { return poster + "\x00" + part.Style() }

// turn exchanges the counters where they are mixed up. fresh are the headers of unknown
// files, count tells how many each of these files has.
func (b *batch) turn(articles []nntp.Article, parts []parse.Part, keys []string, fresh []int, count map[string]int) error {
	turned := map[string][]int{} // key of the actual file -> headers
	right := map[int]parse.Part{}
	telling := map[string]bool{}
	names := map[string]string{} // key of the actual file -> its name
	place := map[string]int{}    // name -> the number of all articles, or 0 if there are several
	proper := ""
	for _, i := range fresh {
		if count[keys[i]] >= enoughTurned { // this one is as it should be
			if len(b.files.mixed) > 0 && keys[i] != proper {
				delete(b.files.mixed, habit(articles[i].Poster, parts[i]))
				proper = keys[i]
			}
			continue
		}
		if part, name, tells, ok := parts[i].Turn(); ok {
			key := string(appendKey(nil, articles[i].Poster, part))
			turned[key], right[i], telling[key] = append(turned[key], i), part, tells
			name = articles[i].Poster + "\x00" + name
			names[key] = name
			if known, seen := place[name]; !seen {
				place[name] = parts[i].Number
			} else if known != parts[i].Number {
				place[name] = 0
			}
		}
	}
	var unsure [][]byte
	byDigest := map[string]string{}
	accept := func(key string) {
		for _, i := range turned[key] {
			keys[i], parts[i] = key, right[i]
		}
		delete(turned, key)
	}
	for key, headers := range turned {
		places := map[int]bool{}
		for _, i := range headers {
			places[right[i].Number] = true
		}
		if len(places) < enoughTurned || !telling[key] && (len(places) < enoughSame || place[names[key]] == 0) {
			continue
		}
		if len(b.files.mixed) > maxMixed {
			clear(b.files.mixed)
		}
		b.files.mixed[habit(articles[headers[0]].Poster, parts[headers[0]])] = true
		accept(key)
	}
	for key, headers := range turned { // too few to be sure, but perhaps poster or file are known
		first := headers[0]
		// A single counter is what small files of a proper upload have, too
		if _, known := b.files.refs[key]; known || parts[first].Total > 1 && b.files.mixed[habit(articles[first].Poster, parts[first])] {
			accept(key)
			continue
		}
		sum := digest(key)
		unsure, byDigest[string(sum)] = append(unsure, sum), key
	}
	if len(unsure) == 0 {
		return nil
	}
	return b.tx.each(func(scan func(...any) error) error {
		var sum []byte
		err := scan(&sum)
		if err == nil {
			accept(byDigest[string(sum)])
		}
		return err
	}, "SELECT DISTINCT key FROM files WHERE key = ANY(?)", pq.Array(unsure))
}
