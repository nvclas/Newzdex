package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"newzdex/internal/media"
	"newzdex/internal/parse"
)

type Release struct {
	ID         int64    `json:"-"`
	GUID       string   `json:"guid"`
	Name       string   `json:"name"`
	Poster     string   `json:"poster"`
	Groups     []string `json:"groups"`
	Category   int      `json:"category"`
	Size       int64    `json:"size"`
	Files      int      `json:"files"`
	FilesTotal int      `json:"files_total"`
	Completion float64  `json:"completion"`
	Posted     int64    `json:"posted"`
	Checked    int64    `json:"checked"` // last check of the content, 0 = never
	Password   bool     `json:"password"`
	Approved   bool     `json:"approved"`
	Contents   []string `json:"contents"` // files in the archive, as far as known

	Attributes   parse.Attributes `json:"attributes"`    // from name, headers and NFO
	Normalized   string           `json:"normalized"`    // name in a uniform spelling
	Quality      int              `json:"quality"`       // 0 to 100
	Media        *media.Info      `json:"media"`         // null = not readable or not a film
	ResolvedFrom string           `json:"resolved_from"` // where the name comes from, in case the upload has no readable one
	Title        *Title           `json:"title"`         // film or series, if matched

	Junk      []Reason `json:"junk,omitempty"`      // why it is filtered out
	Overruled []Reason `json:"overruled,omitempty"` // for approved releases: which rules were wrong
	titleKey  string
	wanted    bool // matches the wanted terms
}

type File struct {
	id         int64
	subject    string
	groups     string
	Name       string `json:"name"`
	Number     int    `json:"number"`
	Size       int64  `json:"size"`
	Parts      int    `json:"parts"`
	PartsTotal int    `json:"parts_total"`
	Posted     int64  `json:"posted"`
}

func (s *Store) releaseColumns() string {
	return releaseFields + ", " + s.Settings().wishes.condition()
}

const releaseFields = "r.id, r.guid, r.name, r.poster, r.groups, r.category, r.size, r.files, r.files_total, r.completion," +
	" r.posted, r.flags | r.findings, r.checked, r.approved, r.contents, r.attributes, r.quality, r.media, r.resolved_from, r.title_key, r.notes, r.check_notes"

func (s *Store) scanRelease(scan func(...any) error) (r Release, err error) {
	var groups, contents string
	var flags int
	var attributes, probe, notes, checkNotes []byte
	if err = scan(&r.ID, &r.GUID, &r.Name, &r.Poster, &groups, &r.Category, &r.Size, &r.Files, &r.FilesTotal, &r.Completion,
		&r.Posted, &flags, &r.Checked, &r.Approved, &contents, &attributes, &r.Quality, &probe, &r.ResolvedFrom, &r.titleKey,
		&notes, &checkNotes, &r.wanted); err != nil {
		return r, err
	}
	r.Groups, r.Contents, r.Password = strings.Split(groups, ","), splitLines(contents), flags&parse.Password != 0
	r.Attributes = parse.Attributes{Season: -1, Episode: -1, LastEpisode: -1, Languages: []string{}}
	var why, whyChecked []parse.Note
	for _, part := range []struct {
		raw    []byte
		target any
	}{{attributes, &r.Attributes}, {probe, &r.Media}, {notes, &why}, {checkNotes, &whyChecked}} {
		if len(part.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(part.raw, part.target); err != nil {
			return r, err
		}
	}
	r.Normalized = r.Attributes.Normalized()
	if list := reasons(s.Settings().Filter, r, flags, append(why, whyChecked...)); r.Approved {
		r.Overruled = list
	} else {
		r.Junk = list
	}
	return r, nil
}

// readReleases reads the result of a query with releaseColumns.
func (s *Store) readReleases(query string, args ...any) ([]Release, error) {
	list := []Release{}
	if err := s.db.each(func(scan func(...any) error) error {
		r, err := s.scanRelease(scan)
		list = append(list, r)
		return err
	}, query, args...); err != nil {
		return nil, err
	}
	for i := range list {
		if err := s.attachTitle(&list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (s *Store) Release(guid string) (Release, error) {
	r, err := s.scanRelease(s.db.row("SELECT "+s.releaseColumns()+" FROM releases r WHERE r.guid = ?", guid).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	} else if err != nil {
		return r, err
	}
	return r, s.attachTitle(&r)
}

func (s *Store) DeleteRelease(guid string) error {
	return s.index(true, func(tx conn) error {
		return hit(tx.exec("DELETE FROM releases WHERE guid = ?", guid))
	})
}

func (s *Store) Files(release int64) ([]File, error) {
	files := []File{}
	err := s.db.each(func(scan func(...any) error) error {
		var f File
		err := scan(&f.id, &f.subject, &f.groups, &f.Name, &f.Number, &f.Size, &f.Parts, &f.PartsTotal, &f.Posted)
		files = append(files, f)
		return err
	}, "SELECT id, subject, groups, filename, number, size, parts, parts_total, posted FROM files"+
		" WHERE release_id = ? ORDER BY number < 0, number, filename", release)
	return files, err
}
