package parse

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

type Category struct {
	ID       int
	Name     string
	Children []Category
}

// Categories follows the numbers and names of Newznab, which programs like Prowlarr
// expect. The names for people are in the language files.
var Categories = []Category{
	{1000, "Console", nil},
	{2000, "Movies", []Category{{2030, "SD", nil}, {2040, "HD", nil}, {2045, "UHD", nil}}},
	{3000, "Audio", []Category{{3010, "MP3", nil}, {3020, "Video", nil}, {3030, "Audiobook", nil}, {3040, "Lossless", nil}}},
	{4000, "PC", []Category{{4010, "0day", nil}, {4020, "ISO", nil}, {4030, "Mac", nil}, {4050, "Games", nil}, {4070, "Android", nil}}},
	{5000, "TV", []Category{{5030, "SD", nil}, {5040, "HD", nil}, {5045, "UHD", nil}, {5060, "Sport", nil}, {5070, "Anime", nil}}},
	{6000, "XXX", nil},
	{7000, "Books", []Category{{7010, "Mags", nil}, {7020, "EBook", nil}, {7030, "Comics", nil}}},
	{8000, "Other", []Category{{8010, "Misc", nil}}},
}

// CategoryName returns "TV > HD" for the API.
func CategoryName(id int) string {
	for _, parent := range Categories {
		if parent.ID != id/1000*1000 {
			continue
		}
		for _, child := range parent.Children {
			if child.ID == id {
				return parent.Name + " > " + child.Name
			}
		}
		return parent.Name
	}
	return "Other"
}

var (
	adultRe     = regexp.MustCompile(`(?i)\bxxx\b`)
	adultWordRe = regexp.MustCompile(`(?i)\b(?:anal|blowjob|bukkake|cocks?|creampie|cum|cumshots?|deepthroat|fick(?:en|t)|fotzen?|fuck(?:ed|ing|s)?|gangbang|gefickt|handjob|labia|milfs?|porno?|pornos|pussy|pussies|sperma|threesome|tits|vagina)\b`)
	softwareRe  = regexp.MustCompile(`(?i)\b(?:linux|debian|ubuntu|fedora|archlinux|opensuse|freebsd|windows|macos|amd64|x86[ _]64|x64|arm64|setup|portable)\b`)
	imageRe     = regexp.MustCompile(`(?i)\b(?:iso|dvd|netinst|live)\b`)
	gameRe      = regexp.MustCompile(`(?i)\b(?:nsw|switch|ps[2-5]|psvita|xbox(?:360|one)?|wiiu?|3ds)\b`)
	audiobookRe = regexp.MustCompile(`(?i)\b(?:hörbuch|hoerbuch|audiobook|ungekürzt|unabridged|librivox)\b`)
	losslessRe  = regexp.MustCompile(`(?i)\b(?:flac|lossless|24[ -]?bit)\b`)
	mp3Re       = regexp.MustCompile(`(?i)\b(?:mp3|320 ?kbps|vbr)\b`)
	ebookRe     = regexp.MustCompile(`(?i)\b(?:epub|ebook|e-book|mobi|azw3|retail pdf)\b`)
	magazineRe  = regexp.MustCompile(`(?i)\b(?:magazin|magazine|zeitschrift|zeitung|ausgabe|issue)\b|\bnr[ .]?\d+\b`)
	comicRe     = regexp.MustCompile(`(?i)\b(?:comic|comics|manga)\b`)

	documentaryRe = regexp.MustCompile(`(?i)\bdo[ck]u(?:mentary|mentation)?\b`)
	seriesRe      = regexp.MustCompile(`(?i)\b(?:tv|die|mini|komplette)[ .-]?serie\b|\bcomplete[ .]series\b`)
	sportRe       = regexp.MustCompile(`(?i)\b(?:spieltag|bundesliga|(?:premier|champions|europa|conference)[ .]league|dfb[ .-]pokal` +
		`|formel[ .]?1|formula[ .]?1|moto ?gp|dtm|wwe|wrestlemania|ufc[ .]\d+|nfl|(?:fifa|fussball|handball|eishockey)[ .-]*(?:wm|em))\b`)

	consoleRe  = regexp.MustCompile(`\.(?:console|nintendo|playstation|ps\d|xbox|wii)`)
	tvGroupRe  = regexp.MustCompile(`\.(?:tv|hdtv|teevee|tvseries)\b`)
	movieRe    = regexp.MustCompile(`\.(?:movies|dvd|x264|x265|bluray|uhd|moovee)`)
	adultGroup = regexp.MustCompile(`erotica|\.xxx|\.sex`)
)

// IsVideo tells whether the name announces a film or a series.
func IsVideo(name string) bool { return Describe(name).Video() }

// hints are the attributes that decide on the category.
type hints struct {
	Attributes
	text, group string
	extensions  map[string]bool
	film        bool // according to the film database
	episodes    bool // the files are episodes
}

func (e hints) has(names string) bool {
	for name := range strings.FieldsSeq(names) {
		if e.extensions[name] {
			return true
		}
	}
	return false
}

func (e hints) in(part string) bool { return strings.Contains(e.group, part) }

// adult goes by the name. One word alone may be part of the title of a film, and
// groups for adults also receive ordinary films and series.
func (e hints) adult() bool {
	words := adultWordRe.FindAllString(strings.ToLower(e.text), -1)
	slices.Sort(words)
	return adultRe.MatchString(e.text) || len(slices.Compact(words)) > 1 || adultGroup.MatchString(e.group) && !e.Video()
}

// categoryRules apply from top to bottom, the first match decides. What is really in
// the files comes before the name, and the name before the group: all sorts of
// things end up in groups.
var categoryRules = []struct {
	category int
	applies  func(hints) bool
}{
	{6000, hints.adult},

	// files
	{7030, func(e hints) bool { return e.has("cbr cbz") }},
	{3020, func(e hints) bool {
		return e.has(videoFiles) && !e.Series() && (e.in(".sounds") || e.in(".music"))
	}},
	{categoryVideo, func(e hints) bool { return e.has(videoFiles) }},
	{3030, func(e hints) bool {
		return e.has("m4b") || e.has(musicFiles) && (audiobookRe.MatchString(e.text) || e.in("audiobook"))
	}},
	{3040, func(e hints) bool { return e.has("flac wav ape") }},
	{3010, func(e hints) bool { return e.has("mp3") }},
	{3000, func(e hints) bool { return e.has(musicFiles) }},
	{4070, func(e hints) bool { return e.has("apk") }},
	{4030, func(e hints) bool { return e.has("dmg pkg") }},
	{1000, func(e hints) bool { return e.has("nsp xci") }},
	{4000, func(e hints) bool { return e.has("deb rpm appimage") }},
	{4010, func(e hints) bool { return e.has("exe msi") && !e.Video() }},
	{categoryVideo, func(e hints) bool { return e.has("iso img") && e.Video() }},
	{4020, func(e hints) bool { return e.has("iso img") && !gameRe.MatchString(e.text) }},
	{7010, func(e hints) bool { return e.has("pdf") && magazineRe.MatchString(e.text) }},
	{7020, func(e hints) bool { return e.has("epub mobi azw3 pdf") }},

	// name
	{categoryVideo, func(e hints) bool { return e.Video() }},
	{4020, func(e hints) bool { return softwareRe.MatchString(e.text) && imageRe.MatchString(e.text) }},
	{4000, func(e hints) bool { return softwareRe.MatchString(e.text) }},
	{1000, func(e hints) bool { return gameRe.MatchString(e.text) }},
	{3030, func(e hints) bool { return audiobookRe.MatchString(e.text) }},
	{3040, func(e hints) bool { return losslessRe.MatchString(e.text) }},
	{3010, func(e hints) bool { return mp3Re.MatchString(e.text) }},
	{7030, func(e hints) bool { return comicRe.MatchString(e.text) }},
	{7020, func(e hints) bool { return ebookRe.MatchString(e.text) }},

	// group
	{7030, func(e hints) bool { return e.in("comics") }},
	{3030, func(e hints) bool { return e.in("audiobook") }},
	{7020, func(e hints) bool { return e.in("book") }},
	{3040, func(e hints) bool { return e.in("lossless") }},
	{3010, func(e hints) bool { return e.in(".sounds.mp3") }},
	{3000, func(e hints) bool { return e.in(".sounds") || e.in(".music") }},
	{4030, func(e hints) bool { return e.in(".mac.") || strings.HasSuffix(e.group, ".mac") }},
	{1000, func(e hints) bool { return consoleRe.MatchString(e.group) }},
	{4050, func(e hints) bool { return e.in(".games") }},
	{categoryVideo, func(e hints) bool {
		return e.in(".anime") || tvGroupRe.MatchString(e.group) || movieRe.MatchString(e.group)
	}},
}

const (
	categoryVideo = -1 // film or series, see videoCategory
	videoFiles    = "mkv mp4 avi wmv m4v mov ts m2ts vob mpg mpeg webm"
	musicFiles    = "mp3 m4a aac ogg opus wma"
)

// Categorize classifies a release by name, groups and file names.
func Categorize(known Evidence) int {
	e := hints{known.Described, strings.ReplaceAll(known.Name, "_", " "), strings.ToLower(strings.Join(known.Groups, " ")), map[string]bool{}, known.Film, false}
	for _, file := range slices.Concat(known.Files, known.Contents) {
		e.extensions[Extension(file)] = true
		e.episodes = e.episodes || video[Extension(file)] && !IsSample(file) && episodesRe.MatchString(strings.ReplaceAll(path.Base(file), "_", " "))
	}
	for _, rule := range categoryRules {
		if !rule.applies(e) {
			continue
		}
		if rule.category == categoryVideo {
			return videoCategory(e)
		}
		return rule.category
	}
	return 8010
}

func videoCategory(e hints) int {
	parent := 2000
	documentary := documentaryRe.MatchString(e.text)
	series := e.Series() || e.episodes || seriesRe.MatchString(e.text)
	switch {
	case e.Season < 0 && !documentary && sportRe.MatchString(e.text):
		return 5060
	case e.in(".anime") && (series || e.Year == 0):
		return 5070
	case series, e.Year == 0 && (documentary && e.Source == "HDTV" || tvGroupRe.MatchString(e.group) && !e.cinema(documentary)):
		parent = 5000
	}
	switch e.Resolution {
	case "2160p":
		return parent + 45
	case "1440p", "1080p", "720p":
		return parent + 40
	case "576p", "480p":
		return parent + 30
	}
	if e.Codec == "XviD" || e.Source == "DVD" {
		return parent + 30
	}
	return parent
}

// cinema tells whether something from a group for series is a film all the same.
func (e hints) cinema(documentary bool) bool {
	return e.film || !documentary && (e.Source == "BluRay" || e.Source == "Remux")
}
