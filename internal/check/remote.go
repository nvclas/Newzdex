package check

import (
	"context"
	"errors"

	"newzdex/internal/nntp"
	"newzdex/internal/yenc"
)

var (
	errDamaged = errors.New("article is damaged")
	errTooFar  = errors.New("this would take too many articles")
	errMissing = errors.New("this position is not known")
)

const maxFetches = 10

// reader downloads and decodes articles, each one only once.
type reader struct {
	ctx    context.Context
	source Source
	parts  map[string]yenc.Part
}

func (r *reader) article(id string) (yenc.Part, error) {
	if part, ok := r.parts[id]; ok {
		return part, nil
	}
	if len(r.parts) >= maxFetches {
		return yenc.Part{}, errTooFar
	}
	if err := r.ctx.Err(); err != nil {
		return yenc.Part{}, err
	}
	body, err := r.source.Body(id)
	if err != nil {
		return yenc.Part{}, err
	}
	part, err := yenc.Decode(body)
	if err == nil && part.Damaged {
		err = errDamaged
	}
	if err == nil {
		r.parts[id] = part
	}
	return part, err
}

func (r *reader) first(f File) (yenc.Part, error) { return r.article(f.Segments[0].MessageID) }

// unreadable tells whether the article is to blame and not the connection.
func unreadable(err error) bool {
	return errors.Is(err, errDamaged) || errors.Is(err, yenc.ErrNoYEnc) || nntp.IsMissing(err)
}

// wholeFile reads at any position of an archive that is spread over many articles
// and volumes, and only downloads the articles it needs for that.
type wholeFile struct {
	*reader
	volumes []File
}

func (w *wholeFile) part(volume, index int) (yenc.Part, error) {
	if volume >= len(w.volumes) || index >= len(w.volumes[volume].Segments) {
		return yenc.Part{}, errMissing
	}
	return w.article(w.volumes[volume].Segments[index].MessageID)
}

// ReadAt implements io.ReaderAt. All volumes but the last have the same size, and so
// do all parts of a volume, so the position can be calculated.
func (w *wholeFile) ReadAt(p []byte, offset int64) (n int, err error) {
	first, err := w.part(0, 0)
	if err != nil {
		return 0, err
	}
	partSize, volumeSize := int64(len(first.Data)), max(first.FileSize, 1)
	if partSize == 0 {
		return 0, errMissing
	}
	for n < len(p) {
		position := offset + int64(n)
		volume, inVolume := int(position/volumeSize), position%volumeSize
		part, err := w.part(volume, int(inVolume/partSize))
		if err != nil {
			return n, err
		}
		start := inVolume - part.Offset
		if start < 0 || start >= int64(len(part.Data)) {
			return n, errMissing
		}
		n += copy(p[n:], part.Data[start:])
	}
	return n, nil
}
