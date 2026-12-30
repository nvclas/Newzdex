package store

import (
	"time"

	"newzdex/internal/parse"
)

// fraud are reasons that point to intent, unlike a gap in the upload.
const fraud = parse.Password | parse.Suspicious | parse.Bait | parse.Implausible | parse.Mislabeled | parse.Damaged

const (
	fewFakes  = 3  // below this it may be an accident
	fakeShare = 60 // percent
)

// Suspect is a poster with a conspicuous amount of filtered releases.
type Suspect struct {
	Poster   string `json:"poster"`
	Fakes    int    `json:"fakes"`
	Releases int    `json:"releases"`
	Last     int64  `json:"last"`
}

// Suspects suggests posters for the block list. Blocking is done by hand, so that a
// mistake of the filters does not make everything by someone disappear. Approved
// releases speak for a poster.
func (s *Store) Suspects() ([]Suspect, error) {
	list := []Suspect{}
	blocked := s.Settings().Filter.BlockedPosters
	// What was deleted is only in the log any more
	err := s.db.each(func(scan func(...any) error) error {
		var x Suspect
		err := scan(&x.Poster, &x.Fakes, &x.Releases, &x.Last)
		if blockedBy(blocked, x.Poster) == "" {
			list = append(list, x)
		}
		return err
	}, "SELECT poster, count(*) FILTER (WHERE fake), count(*), max(time) FROM ("+
		"SELECT poster, (flags | findings) & ? <> 0 AND NOT approved AS fake, posted AS time FROM releases"+
		" WHERE checked > 0 OR (flags | findings) & ? <> 0"+
		" UNION ALL SELECT poster, TRUE, time FROM rejects WHERE time > ? AND string_to_array(reasons, ',') &&"+
		" ARRAY['password', 'suspicious', 'bait', 'implausible', 'mislabeled', 'damaged']) seen"+
		" GROUP BY poster HAVING count(*) FILTER (WHERE fake) >= ? AND count(*) FILTER (WHERE fake) * 100 >= ? * count(*) ORDER BY 2 DESC LIMIT 50",
		fraud, fraud, time.Now().Unix()-90*day, fewFakes, fakeShare)
	return list, err
}
