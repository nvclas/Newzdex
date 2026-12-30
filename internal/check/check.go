// Package check examines releases before anyone downloads them in vain: Are the
// articles still there, is the archive intact, without a password and what its name
// says?
package check

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/big"
	"slices"
	"strings"

	"newzdex/internal/archive"
	"newzdex/internal/i18n"
	"newzdex/internal/media"
	"newzdex/internal/nntp"
	"newzdex/internal/parse"
	"newzdex/internal/store"
	"newzdex/internal/yenc"
)

// Flags are the junk reasons that only this check decides on. What follows from file
// names and headers is up to parse.Judge.
const Flags = parse.Password | parse.Damaged | parse.Unavailable | parse.Suspicious

const (
	firstSamples  = 4  // if all of these are missing, that is usually enough
	samples       = 12 // this many articles are looked up if none is missing
	moreSamples   = 10 // otherwise so many more at a time, until the case is clear
	maxSamples    = 80
	doubt         = 0.001 // how likely an error may be to call a case clear
	hiddenReserve = 10    // percent, in case random names hide which files are PAR2
	maxNFOSize    = 200_000
	maxIndexSize  = 4_000_000
	maxContentLog = 200
)

// Source delivers articles. In production it is an nntp.Client.
type Source interface {
	Missing(messageIDs []string) ([]string, error)
	Body(messageID string) ([]byte, error)
}

// File is a file with its articles.
type File struct {
	Name     string
	Size     int64
	Segments []store.Segment
}

// inspection collects the findings about a release.
type inspection struct {
	*reader
	store.CheckResult
	hidden     bool // the upload only has random names
	candidates []parse.Candidate
	sampled    bool // what is known about the film comes from a sample
}

func (i *inspection) find(flag int, key string, args ...any) {
	i.Findings |= flag
	i.Notes = append(i.Notes, parse.Note{Flag: flag, Message: i18n.T(key, args...)})
}

// Release checks a release. An error means that the check was not possible, not that
// the release is bad.
func Release(ctx context.Context, source Source, name string, files []File) (store.CheckResult, error) {
	i := &inspection{reader: &reader{ctx: ctx, source: source, parts: map[string]yenc.Part{}}, hidden: parse.NameFlags(name) != 0}
	if present, err := i.sample(files); err != nil || !present {
		return i.CheckResult, err
	}
	if err := i.readNFO(files); err != nil {
		return i.CheckResult, err
	}
	volumes := payload(files)
	if err := i.readPAR2(files, volumes); err != nil {
		return i.CheckResult, err
	}
	if len(volumes) > 0 {
		if err := i.open(files, volumes); err != nil {
			return i.CheckResult, err
		}
	}
	if i.hidden {
		i.Resolved = parse.BestName(i.candidates)
	}
	return i.CheckResult, nil
}

// sample looks for evenly spread articles and compares the missing share with what
// the recovery data can make up for. Some servers take a second per article, so it
// asks for no more than it takes to be sure.
func (i *inspection) sample(files []File) (present bool, err error) {
	var ids []string
	recovery := 0
	for _, f := range files {
		if recovers, index := parse.Repairs(f.Name); recovers {
			recovery += len(f.Segments)
		} else if !index {
			for _, segment := range f.Segments {
				ids = append(ids, segment.MessageID)
			}
		}
	}
	if len(ids) == 0 { // only PAR2, that is up to parse.Judge
		return true, nil
	}
	reserve := 100 * recovery / len(ids)
	if i.hidden {
		reserve = max(reserve, hiddenReserve)
	}
	var missing []string
	asked, order := 0, spread(len(ids), maxSamples)
	for next := firstSamples; asked < len(order); {
		var some []string
		for _, position := range order[asked:min(asked+next, len(order))] {
			some = append(some, ids[position])
		}
		if err := i.ctx.Err(); err != nil {
			return false, err
		}
		gone, err := i.source.Missing(some)
		if err != nil {
			return false, err
		}
		asked, missing, next = asked+len(some), append(missing, gone...), moreSamples
		if len(missing) == 0 {
			if asked >= samples {
				return true, nil
			}
			next = samples - asked
			continue
		}
		if tooMany, enough := compare(len(missing), asked, reserve); tooMany {
			break
		} else if enough {
			return true, nil
		}
	}
	if 100*float64(len(missing))/float64(asked) <= float64(reserve) {
		return true, nil
	}
	// Before a release is written off, one of them has to be missing for real
	if _, err := i.source.Body(missing[0]); err == nil {
		return true, nil
	} else if !nntp.IsMissing(err) {
		return false, err
	}
	i.find(parse.Unavailable, "why.samples", "missing", len(missing), "count", asked, "reserve", reserve)
	return false, nil
}

// spread returns up to count positions out of total. However many of them are used,
// they are spread evenly, because each one goes on by the golden ratio.
func spread(total, count int) (positions []int) {
	used := map[int]bool{}
	for n := 1; len(positions) < min(total, count); n++ {
		_, fraction := math.Modf(float64(n) * math.Phi)
		if position := int(fraction * float64(total)); !used[position] {
			used[position] = true
			positions = append(positions, position)
		}
	}
	return positions
}

// compare tells whether a sample already shows clearly that more, or less, is missing
// than the reserve in percent: if as much as the reserve were missing, a sample like
// this one would hardly ever come up.
func compare(missing, asked, reserve int) (tooMany, enough bool) {
	share := min(float64(reserve)/100, 1)
	atLeast, atMost := 0.0, 0.0
	for n := 0; n <= asked; n++ {
		ways, _ := new(big.Float).SetInt(new(big.Int).Binomial(int64(asked), int64(n))).Float64()
		chance := ways * math.Pow(share, float64(n)) * math.Pow(1-share, float64(asked-n))
		if n >= missing {
			atLeast += chance
		}
		if n <= missing {
			atMost += chance
		}
	}
	return atLeast < doubt, atMost < doubt
}

// readPAR2 reads the index of a PAR2 set. With random names there is no telling
// which file that is; most of the time it is the smallest one.
func (i *inspection) readPAR2(files, volumes []File) error {
	var index, smallest *File
	for n := range files {
		f := &files[n]
		if len(f.Segments) == 0 {
			continue
		}
		recovers, listed := parse.Repairs(f.Name)
		if (recovers || listed) && (index == nil || f.Size < index.Size) {
			index = f
		}
		if smallest == nil || f.Size < smallest.Size {
			smallest = f
		}
	}
	if index == nil && i.hidden && len(files) > 1 {
		index = smallest
	}
	if index == nil || index.Size > maxIndexSize && !i.hidden {
		return nil
	}
	part, err := i.first(*index)
	if unreadable(err) {
		return nil
	} else if err != nil {
		return err
	}
	i.protect(archive.ReadPAR2(part.Data))
	return nil
}

func (i *inspection) protect(files []archive.Protected) {
	i.Protected = files
	for _, file := range files {
		if !parse.IsSidecar(file.Name) {
			i.candidates = append(i.candidates, parse.Candidate{Name: file.Name, Source: "par2"})
		}
	}
}

// payload picks the volumes of the largest archive in their order, otherwise the
// largest single file.
func payload(files []File) []File {
	sets, sizes := map[string][]File{}, map[string]int64{}
	var best string
	var largest []File
	for _, f := range files {
		if len(f.Segments) == 0 || parse.IsSidecar(f.Name) {
			continue
		}
		if len(largest) == 0 || f.Size > largest[0].Size {
			largest = []File{f}
		}
		if set, ok := parse.ArchiveSet(f.Name); ok {
			sets[set] = append(sets[set], f)
			if sizes[set] += f.Size; sizes[set] > sizes[best] {
				best = set
			}
		}
	}
	if best == "" {
		return largest
	}
	slices.SortFunc(sets[best], func(a, b File) int { return parse.CompareVolumes(a.Name, b.Name) })
	return sets[best]
}

// open looks into the archive or the file.
func (i *inspection) open(files, volumes []File) error {
	first := volumes[0].Name
	start, err := i.first(volumes[0])
	switch {
	case errors.Is(err, errDamaged), errors.Is(err, yenc.ErrNoYEnc):
		i.find(parse.Damaged, "why.checksum", "file", first)
		return nil
	case errors.Is(err, errTooFar):
		return nil
	case nntp.IsMissing(err):
		i.find(parse.Unavailable, "why.first_missing", "file", first)
		return nil
	case err != nil:
		return err
	}
	kind := archive.Detect(start.Data)
	if kind == archive.PAR2 && len(files) > 1 { // a random name, so go on with the next largest file
		rest := slices.DeleteFunc(slices.Clone(files), func(f File) bool { return f.Size >= volumes[0].Size })
		if volumes = payload(rest); len(volumes) == 0 {
			return nil
		}
		return i.open(rest, volumes)
	}
	i.Fingerprint = archive.Fingerprint(start.Data, start.FileSize)
	if kind == archive.PAR2 { // the release is itself just a piece of a PAR2 set
		i.Suffix = ".par2"
		if archive.HasRecovery(start.Data) {
			i.Suffix = ".vol0+1.par2"
		}
		i.protect(archive.ReadPAR2(start.Data))
		return nil
	}
	if kind == archive.Program && !parse.IsProgram(first) {
		i.find(parse.Suspicious, "why.disguised", "file", first)
		return nil
	}
	if want := expectedType(first); want != archive.Unknown && kind != want {
		i.find(parse.Damaged, "why.wrong_type", "file", first, "type", i18n.T("filetype."+string(want)))
		return nil
	}
	if info, ok := media.Probe(start.Data); ok {
		i.Media = &info
	}

	whole := &wholeFile{reader: i.reader, volumes: volumes}
	report, err := archive.Inspect(start.Data, whole)
	switch {
	case errors.Is(err, archive.ErrNotAnArchive):
		i.candidates = append(i.candidates, parse.Candidate{Name: start.Name, Source: "yenc"})
		return nil
	case errors.Is(err, archive.ErrUnsupported), errors.Is(err, errTooFar), errors.Is(err, errMissing), unreadable(err):
		return nil // the directory is not readable, but the sample was fine
	case err != nil:
		return err
	}
	if report.Encrypted {
		i.find(parse.Password, "why.encrypted", "file", first)
	}
	if report.Damaged {
		i.find(parse.Damaged, "why.broken_header", "file", first)
	}
	i.list("", report.Files)
	i.candidates = append(i.candidates, parse.Candidate{Name: start.Name, Source: "yenc"})
	return nil
}

// list takes over the file list. Uncompressed files that start within the downloaded
// piece can be examined right away.
func (i *inspection) list(prefix string, files []archive.Entry) {
	for _, entry := range files {
		if len(i.Contents) >= maxContentLog {
			return
		}
		name := prefix + strings.ReplaceAll(entry.Name, "\n", " ")
		i.Contents = append(i.Contents, name)
		i.candidates = append(i.candidates, parse.Candidate{Name: name, Source: "archive"})
		if folder, _, nested := strings.Cut(name, "/"); nested { // often only the folder has the right name
			i.candidates = append(i.candidates, parse.Candidate{Name: folder, Source: "archive"})
		}

		data := entry.Data()
		if len(data) < 16 {
			continue
		}
		kind := archive.Detect(data)
		if kind == archive.Program && !parse.IsProgram(name) {
			i.find(parse.Suspicious, "why.disguised", "file", name)
		} else if want := expectedType(name); want != archive.Unknown && kind != want {
			i.find(parse.Damaged, "why.wrong_type", "file", name, "type", i18n.T("filetype."+string(want)))
		}
		if info, ok := media.Probe(data); ok {
			i.watch(info, parse.IsSample(name))
		}
		if prefix != "" {
			continue // one level deep is enough
		}
		// 7z keeps its directory at the end, which is not available here
		if inner, err := archive.Inspect(data, bytes.NewReader(data)); err == nil {
			if inner.Encrypted {
				i.find(parse.Password, "why.encrypted_inside", "file", name)
			}
			i.list(name+"/", inner.Files)
		}
	}
}

// watch takes over what the headers of a film say. A sample has the picture and the
// sound of the film, but not its runtime, so it only counts until the film turns up.
func (i *inspection) watch(info media.Info, sample bool) {
	if i.Media != nil && (sample || !i.sampled) {
		return
	}
	if sample {
		info.Seconds = 0
	}
	i.Media, i.sampled = &info, sample
}

// expectedType returns the kind a file must be according to its extension.
func expectedType(name string) archive.Type {
	lower := strings.ToLower(name)
	for suffix, kind := range map[string]archive.Type{".rar": archive.RAR, ".7z": archive.SevenZip,
		".7z.001": archive.SevenZip, ".zip": archive.ZIP, ".epub": archive.ZIP, ".pdf": archive.Document,
		".mkv": archive.Media, ".mp4": archive.Media, ".avi": archive.Media, ".flac": archive.Media} {
		if strings.HasSuffix(lower, suffix) {
			return kind
		}
	}
	return archive.Unknown
}

func (i *inspection) readNFO(files []File) error {
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".nfo") || f.Size > maxNFOSize || len(f.Segments) == 0 {
			continue
		}
		part, err := i.first(f)
		if unreadable(err) {
			continue
		} else if err != nil {
			return err
		}
		if archive.Detect(part.Data) == archive.Unknown {
			i.NFO = decodeNFO(part.Data)
			i.candidates = append(i.candidates, parse.Candidate{Name: parse.ReadNFO(i.NFO).Name, Source: "nfo"})
			return nil
		}
	}
	return nil
}
