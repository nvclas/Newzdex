package check

import (
	"errors"
	"fmt"
	"math/bits"
	"net/textproto"
	"os"
	"slices"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/parse"
	"newzdex/internal/store"
)

// shelf keeps articles in memory.
type shelf struct {
	bodies map[string][]byte
	loaded int
	asked  int
	broken error
	denies bool // claims that everything is missing
}

func (s *shelf) Missing(ids []string) (missing []string, err error) {
	s.asked += len(ids)
	for _, id := range ids {
		if _, ok := s.bodies[id]; !ok || s.denies {
			missing = append(missing, id)
		}
	}
	return missing, s.broken
}

func (s *shelf) Body(id string) ([]byte, error) {
	s.loaded++
	if body, ok := s.bodies[id]; ok {
		return []byte(strings.ReplaceAll(string(body), "\r\n", "\n")), nil
	}
	return nil, &textproto.Error{Code: 430, Msg: "missing"}
}

// put shelves a file in pieces of partSize bytes.
func (s *shelf) put(name string, data []byte, partSize int) File {
	f := File{Name: name, Size: int64(len(data))}
	for start := 0; start < len(data); start += partSize {
		id := fmt.Sprintf("%s-%d", name, start)
		s.bodies[id] = fakes.YEnc(name, data, start, min(start+partSize, len(data)))
		f.Segments = append(f.Segments, store.Segment{Number: start/partSize + 1, MessageID: id})
	}
	return f
}

func newShelf() *shelf { return &shelf{bodies: map[string][]byte{}} }

func sample(t *testing.T, name string) []byte {
	data, err := os.ReadFile("../archive/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFindings(t *testing.T) {
	cases := map[string]struct {
		title, file string
		data        []byte
		want        int
	}{
		"fine":                        {"Debian 12", "debian.part1.rar", fakes.RAR(false, "debian.iso"), 0},
		"password":                    {"Debian 12", "debian.part1.rar", fakes.RAR(true, "debian.iso"), parse.Password},
		"password, real RAR 5":        {"Debian 12", "debian.rar", sample(t, "rar5-psw.rar"), parse.Password},
		"file list encrypted":         {"Debian 12", "debian.rar", sample(t, "rar3-comment-hpsw.rar"), parse.Password},
		"password, real 7z":           {"Debian 12", "debian.7z", sample(t, "hidden.7z"), parse.Password},
		"program as archive":          {"Debian 12", "debian.rar", []byte("MZ\x90"), parse.Suspicious},
		"program as film":             {"Doku 1080p", "doku.mkv", []byte("MZ\x90"), parse.Suspicious},
		"open program":                {"Setup Tool", "setup.exe", []byte("MZ\x90"), 0},
		"nonsense instead of archive": {"Debian 12", "debian.rar", []byte("plain text"), parse.Damaged},
		"unknown file":                {"Debian 12", "debian.iso", []byte("irgendwas"), 0},
		"program named film":          {"Doku 1080p", "doku.rar", stored("doku.mkv", "MZ\x90 and quite a bit more"), parse.Suspicious},
		"text named film":             {"Doku 1080p", "doku.rar", stored("doku.mkv", "The password is on our website"), parse.Damaged},
		"password inside":             {"Debian 12", "debian.rar", stored("innen.rar", string(fakes.RAR(true, "debian.iso"))), parse.Password},
	}
	for name, c := range cases {
		s := newShelf()
		result, err := Release(t.Context(), s, c.title, []File{s.put(c.file, c.data, 5000)})
		if err != nil || result.Findings != c.want || len(result.Notes) != bits.OnesCount(uint(c.want)) {
			t.Errorf("%s: %b instead of %b, %v (%v)", name, result.Findings, c.want, result.Notes, err)
		}
	}
}

func stored(name, data string) []byte {
	return fakes.StoredRAR(fakes.Content{Name: name, Data: []byte(data)})
}

func TestMediaInsideArchive(t *testing.T) {
	s := newShelf()
	film := fakes.StoredRAR(fakes.Content{Name: "doku.nfo", Data: []byte("Hello")}, fakes.Content{Name: "doku.mkv", Data: fakes.MKV(2700, 1920, 1080, "ger", "eng")})
	result, err := Release(t.Context(), s, "Doku 1080p", []File{s.put("doku.part1.rar", film, 50_000), s.put("doku.part2.rar", []byte("more"), 50_000)})
	if err != nil || result.Findings != 0 || result.Media == nil || result.Media.Seconds != 2700 || result.Media.Height != 1080 || len(result.Media.Audio) != 2 {
		t.Errorf("%+v %+v %v", result, result.Media, err)
	}
}

func TestSampleIsNotTheFilm(t *testing.T) {
	excerpt := fakes.Content{Name: "Sample/grp-film-sample.mkv", Data: fakes.MKV(60, 3840, 1600, "ger", "eng")}
	film := fakes.Content{Name: "grp-film.mkv", Data: fakes.MKV(5400, 3840, 1600, "ger")}
	for name, c := range map[string]struct {
		contents        []fakes.Content
		seconds, tracks int
	}{
		"only the sample in reach": {[]fakes.Content{excerpt}, 0, 2},
		"sample first":             {[]fakes.Content{excerpt, film}, 5400, 1},
		"film first":               {[]fakes.Content{film, excerpt}, 5400, 1},
	} {
		s := newShelf()
		result, err := Release(t.Context(), s, "Film 2160p", []File{s.put("film.rar", fakes.StoredRAR(c.contents...), 50_000)})
		if err != nil || result.Media == nil || result.Media.Seconds != c.seconds || result.Media.Height != 1600 || len(result.Media.Audio) != c.tracks {
			t.Errorf("%s: %+v %v", name, result.Media, err)
		}
	}
}

func TestRandomNamesAreResolved(t *testing.T) {
	const random, real = "a8f3c0d19e77b2aa4410", "Sintel.2010.1080p.WEB-DL.H.264-DEMO"
	archive := fakes.StoredRAR(fakes.Content{Name: "film.mkv", Data: append(fakes.MKV(888, 1920, 818), make([]byte, 1000)...)})
	telling := fakes.RAR(false, real+".mkv")
	cases := map[string]struct {
		files  func(s *shelf) []File
		source string
	}{
		"PAR2": {func(s *shelf) []File {
			return []File{s.put(random+".part1.rar", archive, 5000), s.put(random+".par2", fakes.PAR2(fakes.Content{Name: real + ".part1.rar", Data: archive}), 5000)}
		}, "par2"},
		"PAR2 without extension": {func(s *shelf) []File {
			return []File{s.put(random, archive, 5000), s.put("b7"+random, fakes.PAR2(fakes.Content{Name: real + ".rar", Data: archive}), 5000)}
		}, "par2"},
		"archive": {func(s *shelf) []File { return []File{s.put(random+".rar", telling, 5000)} }, "archive"},
		"NFO": {func(s *shelf) []File {
			return []File{s.put(random+".rar", archive, 5000), s.put(random+".nfo", []byte("Release Name: "+real), 5000)}
		}, "nfo"},
		"yEnc": {func(s *shelf) []File {
			f := s.put(real+".rar", archive, 5000)
			f.Name = random + ".rar"
			return []File{f}
		}, "yenc"},
		"nothing to find": {func(s *shelf) []File { return []File{s.put(random+".rar", archive, 5000)} }, ""},
	}
	for name, c := range cases {
		s := newShelf()
		result, err := Release(t.Context(), s, random, c.files(s))
		want := parse.Candidate{Name: real, Source: c.source}
		if c.source == "" {
			want.Name = ""
		}
		if err != nil || result.Resolved != want {
			t.Errorf("%s: %+v %v", name, result.Resolved, err)
		}
	}
	s := newShelf()
	if result, _ := Release(t.Context(), s, "Title of its own", cases["PAR2"].files(s)); result.Resolved.Name != "" || len(result.Protected) != 1 {
		t.Errorf("readable name was replaced: %+v", result)
	}
}

func TestDirectoryOfSplitArchiveIsFound(t *testing.T) {
	s, data := newShelf(), sample(t, "plain.7z")
	var files []File
	for i := 0; i*1000 < len(data); i++ {
		files = append(files, s.put(fmt.Sprintf("x.7z.%03d", i+1), data[i*1000:min((i+1)*1000, len(data))], 300))
	}
	slices.Reverse(files) // the names determine the order
	result, err := Release(t.Context(), s, "x", files)
	if err != nil || result.Findings != 0 || !slices.Contains(result.Contents, "in/sub/film.mkv") {
		t.Errorf("%+v %v", result, err)
	}
	if s.loaded > maxFetches {
		t.Errorf("%d articles downloaded", s.loaded)
	}
}

func TestMissingArticles(t *testing.T) {
	s := newShelf()
	f := s.put("debian.part1.rar", append(fakes.RAR(false, "debian.iso"), make([]byte, 100_000)...), 1000)
	remove := func(count int) {
		for _, segment := range f.Segments[len(f.Segments)-count:] {
			delete(s.bodies, segment.MessageID)
		}
	}
	repair := s.put("debian.vol0+10.par2", make([]byte, 10_000), 1000)
	remove(9) // just under 9 %
	if result, err := Release(t.Context(), s, "debian", []File{f, repair}); err != nil || result.Findings != 0 {
		t.Errorf("repairable: %+v %v", result, err)
	}
	if result, err := Release(t.Context(), s, "debian", []File{f}); err != nil || result.Findings != parse.Unavailable {
		t.Errorf("without recovery data: %+v %v", result, err)
	}
	remove(40)
	if result, err := Release(t.Context(), s, "debian", []File{f, repair}); err != nil || result.Findings != parse.Unavailable {
		t.Errorf("too much: %+v %v", result, err)
	}
}

// Many servers take a second per article they do not have.
func TestNoMoreQuestionsThanNecessary(t *testing.T) {
	for _, c := range []struct {
		name                    string
		gone, recovery, percent int // articles that are missing, for repair, share that is gone
		findings, asked, loaded int
	}{
		{"everything there", 0, 100, 0, 0, samples, 1},
		{"everything gone", 1, 100, 100, parse.Unavailable, firstSamples, 1},
		{"everything gone, nothing to repair with", 1, 0, 100, parse.Unavailable, firstSamples, 1},
		{"half gone", 1, 100, 50, parse.Unavailable, 22, 1},
		{"a little gone, a lot to repair with", 1, 500, 4, 0, 32, 1},
	} {
		s := newShelf()
		f := s.put("debian.part1.rar", append(fakes.RAR(false, "debian.iso"), make([]byte, 1_000_000)...), 1000)
		for n, segment := range f.Segments {
			if n%100 < c.percent && (n > 0 || c.percent == 100) {
				delete(s.bodies, segment.MessageID)
			}
		}
		files := []File{f}
		if c.recovery > 0 {
			files = append(files, s.put("debian.vol0+10.par2", make([]byte, c.recovery*1000), 1000))
		}
		result, err := Release(t.Context(), s, "debian", files)
		if err != nil || result.Findings != c.findings || s.asked > c.asked || s.loaded < c.loaded {
			t.Errorf("%s: findings %d, asked for %d, loaded %d, %v", c.name, result.Findings, s.asked, s.loaded, err)
		}
	}
}

// A server that denies having an article but delivers it is not to be trusted.
func TestMissingIsVerified(t *testing.T) {
	s := newShelf()
	f := s.put("debian.part1.rar", append(fakes.RAR(false, "debian.iso"), make([]byte, 100_000)...), 1000)
	s.denies = true
	if result, err := Release(t.Context(), s, "debian", []File{f}); err != nil || result.Findings != 0 || len(result.Contents) == 0 {
		t.Errorf("%+v %v", result, err)
	}
}

func TestSpreadIsEvenFromTheStart(t *testing.T) {
	for _, total := range []int{1, 2, 3, 4, 7, 12, 80, 81, 100, 1000, 12_345} {
		positions := spread(total, maxSamples)
		if len(positions) != min(total, maxSamples) {
			t.Fatalf("%d: %d positions", total, len(positions))
		}
		for n := range positions {
			if slices.Contains(positions[:n], positions[n]) || positions[n] < 0 || positions[n] >= total {
				t.Fatalf("%d: position %d in %v", total, positions[n], positions)
			}
		}
		for _, count := range []int{firstSamples, samples, maxSamples} {
			if total < 4*count {
				continue
			}
			some := slices.Clone(positions[:count])
			slices.Sort(some)
			largest := total - some[count-1] + some[0]
			for n := 1; n < count; n++ {
				largest = max(largest, some[n]-some[n-1])
			}
			if largest > 3*total/count {
				t.Errorf("%d of %d: gap of %d in %v", count, total, largest, some)
			}
		}
	}
}

func TestDamagedArticle(t *testing.T) {
	s := newShelf()
	f := s.put("debian.part1.rar", fakes.RAR(false, "debian.iso"), 5000)
	s.bodies[f.Segments[0].MessageID][80] ^= 1
	if result, err := Release(t.Context(), s, "debian", []File{f}); err != nil || result.Findings != parse.Damaged {
		t.Errorf("%+v %v", result, err)
	}
}

func TestConnectionProblemIsNoVerdict(t *testing.T) {
	s := newShelf()
	f := s.put("debian.part1.rar", fakes.RAR(false, "debian.iso"), 5000)
	s.broken = errors.New("connection lost")
	if _, err := Release(t.Context(), s, "debian", []File{f}); err == nil {
		t.Error("failure counts as a result")
	}
}

func TestNFO(t *testing.T) {
	s := newShelf()
	files := []File{s.put("info.nfo", []byte("\xda\xc4\xc4\xbf\r\n\xb3K\x84se\xb3"), 5000), s.put("x.part1.rar", fakes.RAR(false, "x.iso"), 5000)}
	if result, err := Release(t.Context(), s, "x", files); err != nil || result.NFO != "┌──┐\n│Käse│" {
		t.Errorf("%q %v", result.NFO, err)
	}
}

func TestVolumesAreOrdered(t *testing.T) {
	names := []string{"x.part10.rar", "x.part2.rar", "x.part01.rar"}
	slices.SortFunc(names, parse.CompareVolumes)
	old := []string{"x.s00", "x.r01", "x.rar", "x.r00"}
	slices.SortFunc(old, parse.CompareVolumes)
	if got := strings.Join(append(names, old...), " "); got != "x.part01.rar x.part2.rar x.part10.rar x.rar x.r00 x.r01 x.s00" {
		t.Error(got)
	}
}
