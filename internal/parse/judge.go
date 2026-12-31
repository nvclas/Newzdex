package parse

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"newzdex/internal/i18n"
	"newzdex/internal/media"
)

// Evidence is what is known about a release when it is judged.
type Evidence struct {
	Name      string
	Described Attributes // Describe(Name)
	Groups    []string
	Files     []string    // files of the upload
	Contents  []string    // files in the archive, as far as they were read
	Size      int64       // projected to 100 percent
	Media     *media.Info // headers of the film, if they were read
	Minutes   int         // runtime according to the NFO or a film database
	Film      bool        // the film database has a film by this title
}

// Note explains a junk reason, so that false alarms can be understood.
type Note struct {
	Flag int
	i18n.Message
}

var (
	executable = set("exe scr bat cmd com cpl gadget hta jar js jse lnk msi msp pif ps1 reg vbe vbs wsf wsh")
	// These extensions never have a place in an upload
	malicious = set("scr pif lnk hta cpl gadget jse vbe vbs wsf wsh")
	video     = set(videoFiles)
	music     = set(musicFiles + " flac wav ape m4b")
	readable  = set("epub mobi azw3 pdf cbr cbz")

	baitRe = regexp.MustCompile(`(?i)(?:pass(?:word|wort|wd)?|codec|unlock|decrypt|entsperr|freischalt)[^/]*\.(?:txt|url|html?|rtf|docx?|exe|lnk)$`)
	// "Vlc Mp4 Video Player.exe" next to a film is no player
	playerRe = regexp.MustCompile(`(?i)\b(?:player|codecs?|vlc)\b`)
	// Characters that show a name backwards: "fxe.exe" then looks like "exe.mkv"
	reversedRe = regexp.MustCompile("[\u202a-\u202e\u2066-\u2069]")
)

// Judge rates name, files and headers together.
func Judge(e Evidence) (flags int, notes []Note) {
	add := func(flag int, key string, args ...any) { note(&flags, &notes, flag, i18n.T(key, args...)) }
	flags |= NameFlags(e.Name)

	payload, nested, mediaFiles, otherFiles := false, false, false, false
	program, programs, items := "", 0, []string{}
	for _, file := range e.Files {
		if volumeRe.MatchString(file) {
			payload = payload || !repairRe.MatchString(file)
		} else {
			items = append(items, file)
		}
	}
	items = append(items, e.Contents...)
	for _, file := range items {
		ext := Extension(file)
		inner := Extension(strings.TrimSpace(extensionRe.ReplaceAllString(file, "")))
		switch {
		case volumeRe.MatchString(file):
			nested = nested || !repairRe.MatchString(file)
		case reversedRe.MatchString(file):
			add(Suspicious, "why.reversed", "file", reversedRe.ReplaceAllString(file, ""))
		case malicious[ext]:
			add(Suspicious, "why.contains", "file", file)
		case executable[ext] && (video[inner] || music[inner] || readable[inner]):
			add(Suspicious, "why.double_extension", "file", file)
		case executable[ext] && !(ext == "com" && strings.Contains(strings.ToLower(file), "www.")):
			program = file
			programs++
		case video[ext] || music[ext] || ext == "epub":
			mediaFiles = true
		case !sidecar[ext]:
			otherFiles = true
		}
		payload = payload || !sidecar[ext]
	}
	if !payload && !onlyDocuments(e.Files) {
		add(NoPayload, "why.no_payload")
	}
	// Games come with films and music, but then there are other files as well
	player := programs == 1 && playerRe.MatchString(program) && !playerRe.MatchString(e.Name)
	if program != "" && (e.Described.Video() || mediaFiles && !otherFiles || player) {
		add(Suspicious, "why.program", "file", program)
	}
	if nested || mediaFiles || e.Described.Video() {
		for _, file := range items {
			if baitRe.MatchString(file) {
				add(Bait, "why.contains", "file", file)
			}
		}
	}
	note(&flags, &notes, Implausible, implausible(e, e.Described))
	note(&flags, &notes, Mislabeled, mislabeled(e.Media, e.Described))
	return flags, notes
}

// note records a junk reason, each one only once.
func note(flags *int, notes *[]Note, flag int, why i18n.Message) {
	if !why.Empty() && *flags&flag == 0 {
		*flags |= flag
		*notes = append(*notes, Note{flag, why})
	}
}

// Uploads made up of pictures or texts alone are content, not accompanying files.
func onlyDocuments(files []string) bool {
	for _, file := range files {
		switch Extension(file) {
		case "txt", "jpg", "jpeg", "png", "gif":
			if !volumeRe.MatchString(file) {
				return true
			}
		}
	}
	return false
}

// limits are low on purpose: they are about dummies, not about taste.
var limits = map[string]struct {
	megabytes     int64 // without a known runtime
	kilobits      int64 // per second
	width, height int   // below this the claim is wrong; widescreen has little height, 4:3 little width
}{
	"2160p": {200, 1000, 3000, 1500}, "1440p": {60, 600, 2200, 1300}, "1080p": {40, 400, 1500, 900}, "720p": {40, 200, 1100, 650},
	"576p": {2, 80, 0, 0}, "480p": {2, 80, 0, 0}, "": {2, 60, 0, 0},
}

// implausible compares the size with what name and runtime call for.
func implausible(e Evidence, a Attributes) (none i18n.Message) {
	limit, seconds := limits[a.Resolution], 0
	if e.Media != nil {
		seconds = e.Media.Seconds
	}
	switch {
	case seconds > 0 && e.Minutes >= 10 && seconds < e.Minutes*60/3:
		return i18n.T("why.short", "actual", duration(seconds), "stated", i18n.T("time.minutes", "n", e.Minutes))
	case seconds == 0:
		seconds = e.Minutes * 60
	}
	// A season contains many episodes, so the runtime of one episode says nothing
	if whole := a.Season >= 0 && a.Episode < 0; a.Video() && seconds > 0 && !whole {
		if rate := e.Size * 8 / int64(seconds) / 1000; rate < limit.kilobits {
			return i18n.T("why.bitrate", "size", megabytes(e.Size), "length", duration(seconds), "rate", rate)
		}
		return none
	}
	if a.Video() && a.Resolution != "" && e.Size < limit.megabytes*1e6 {
		return i18n.T("why.too_little", "size", megabytes(e.Size), "what", a.Resolution)
	}
	for _, file := range slices.Concat(e.Files, e.Contents) {
		ext := Extension(file)
		if (video[ext] || ext == "iso" || ext == "img") && e.Size < 2e6 {
			return i18n.T("why.too_little", "size", megabytes(e.Size), "what", file)
		}
		if music[ext] && e.Size < 5e5 {
			return i18n.T("why.too_little", "size", megabytes(e.Size), "what", file)
		}
	}
	return none
}

func mislabeled(info *media.Info, a Attributes) (none i18n.Message) {
	limit := limits[a.Resolution]
	if info == nil || info.Height == 0 || limit.height == 0 || info.Width >= limit.width || info.Height >= limit.height {
		return none
	}
	return i18n.T("why.mislabeled", "stated", a.Resolution, "width", info.Width, "height", info.Height)
}

// megabytes rounds to one decimal place.
func megabytes(size int64) float64 { return math.Round(float64(size)/1e5) / 10 }

func duration(seconds int) i18n.Message {
	if seconds < 120 {
		return i18n.T("time.seconds", "n", seconds)
	}
	return i18n.T("time.minutes", "n", (seconds+30)/60)
}
