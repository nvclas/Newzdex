package store

import (
	"strings"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
)

const (
	keptRejects        = 5000 // the log keeps this many entries
	unreadablePerBatch = 5    // only a sample of random names and unwanted posts, otherwise they crowd out everything else
	rejectsPerBatch    = 50
)

// Reject is an entry in the log of rejections.
type Reject struct {
	Time    int64     `json:"time"`
	Group   string    `json:"group"`
	Name    string    `json:"name"`
	Poster  string    `json:"poster"`
	Reasons []string  `json:"reasons"`
	Detail  i18n.Text `json:"detail"` // what exactly was hit
}

func logRejects(tx conn, list []Reject) error {
	n := len(list)
	times := make([]int64, n)
	groups, names, posters, reasons, details := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, r := range list {
		times[i], groups[i], names[i], posters[i] = r.Time, r.Group, storable(r.Name), storable(r.Poster)
		reasons[i], details[i] = strings.Join(r.Reasons, ","), storable(r.Detail.Encode())
	}
	if _, err := tx.exec("INSERT INTO rejects (time, grp, name, poster, reasons, detail) SELECT * FROM"+
		" unnest(?::bigint[], ?::text[], ?::text[], ?::text[], ?::text[], ?::text[])", pq.Array(times), pq.Array(groups), pq.Array(names),
		pq.Array(posters), pq.Array(reasons), pq.Array(details)); err != nil {
		return err
	}
	_, err := tx.exec("DELETE FROM rejects WHERE id <= (SELECT max(id) FROM rejects) - ?", keptRejects)
	return err
}

// Rejects returns the log, newest first, optionally for one reason only.
func (s *Store) Rejects(reason string, limit, offset int) (total int, list []Reject, err error) {
	const where = " FROM rejects WHERE ? = '' OR ? = ANY(string_to_array(reasons, ','))"
	if err = s.db.row("SELECT count(*)"+where, reason, reason).Scan(&total); err != nil {
		return 0, nil, err
	}
	list = []Reject{}
	err = s.db.each(func(scan func(...any) error) error {
		var r Reject
		var reasons, detail string
		err := scan(&r.Time, &r.Group, &r.Name, &r.Poster, &reasons, &detail)
		r.Detail.Message = i18n.Decode(detail)
		r.Reasons = strings.Split(reasons, ",")
		list = append(list, r)
		return err
	}, "SELECT time, grp, name, poster, reasons, detail"+where+" ORDER BY id DESC LIMIT ? OFFSET ?", reason, reason, limit, offset)
	return total, list, err
}
