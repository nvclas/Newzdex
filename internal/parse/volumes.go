package parse

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

var (
	repairRe     = regexp.MustCompile(`(?i)\.(?:par2|sfv)$`)
	partRarRe    = regexp.MustCompile(`(?i)\.part(\d+)\.rar$`)
	oldRarRe     = regexp.MustCompile(`(?i)\.([r-z])(\d{2,3})$`)
	splitRe      = regexp.MustCompile(`\.(\d{3})$`)
	wholeFirstRe = regexp.MustCompile(`(?i)\.(?:rar|7z|zip)$`)
)

var recoveryRe = regexp.MustCompile(`(?i)\.vol\d+[+-]\d+\.par2$`)

// Repairs tells recovery data (recovers) from the mere index of a PAR2 set (index),
// which cannot replace anything.
func Repairs(name string) (recovers, index bool) {
	recovers = recoveryRe.MatchString(name)
	return recovers, !recovers && strings.HasSuffix(strings.ToLower(name), ".par2")
}

// SplitName returns the name without extensions and whether the file belongs to an
// archive set.
func SplitName(name string) (base string, volume bool) {
	return stripExtensions(name), volumeRe.MatchString(name)
}

// IsSidecar tells whether a file is only an extra (par2, nfo, pictures, …).
func IsSidecar(name string) bool {
	return repairRe.MatchString(name) || !volumeRe.MatchString(name) && sidecar[Extension(name)]
}

// IsProgram tells whether a file openly appears as a program.
func IsProgram(name string) bool { return executable[Extension(name)] }

// ArchiveSet returns the common name of all volumes of an archive.
func ArchiveSet(name string) (set string, ok bool) {
	if repairRe.MatchString(name) || !volumeRe.MatchString(name) {
		return "", false
	}
	return strings.ToLower(volumeRe.ReplaceAllString(name, "")), true
}

// CompareVolumes orders volumes: part1 before part2 before part10, x.rar before
// x.r00.
func CompareVolumes(a, b string) int {
	return cmp.Compare(volumeNumber(a), volumeNumber(b))
}

func volumeNumber(name string) int {
	if m := partRarRe.FindStringSubmatch(name); m != nil {
		return atoi(m[1])
	}
	if m := oldRarRe.FindStringSubmatch(name); m != nil {
		letter := int(strings.ToLower(m[1])[0] - 'r')
		number, _ := strconv.Atoi(m[2])
		return 1 + letter*100 + number
	}
	if m := splitRe.FindStringSubmatch(name); m != nil {
		return atoi(m[1])
	}
	if wholeFirstRe.MatchString(name) {
		return 0
	}
	return 1 << 30
}
