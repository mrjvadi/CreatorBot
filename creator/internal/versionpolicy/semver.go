package versionpolicy

import (
	"regexp"
	"strconv"
)

// Release labels as semantic versions. The order of releases elsewhere is the
// order they were created in; a bug fix is the one thing that is defined by
// its label, because it must stay inside one X.Y line (UPGRADE-CHOICE.md R11).

var labelRe = regexp.MustCompile(`^(\d{1,9})\.(\d{1,9})\.(\d{1,9})(-[0-9A-Za-z.-]+)?$`)

type semver struct {
	major, minor, patch int
	pre                 bool
}

func parse(label string) (semver, bool) {
	m := labelRe.FindStringSubmatch(label)
	if m == nil {
		return semver{}, false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return semver{major: major, minor: minor, patch: patch, pre: m[4] != ""}, true
}

// Line is "X.Y" of a label, or "" when the label is not a semantic version.
func Line(label string) string {
	v, ok := parse(label)
	if !ok {
		return ""
	}
	return strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor)
}

// FixLabel reports whether a release with this label may be a fix: exactly
// X.Y.Z, so that an unfinished build is never installed by itself.
func FixLabel(label string) bool {
	v, ok := parse(label)
	return ok && !v.pre
}

// Covers reports whether the fix moves a bot that runs the release labelled
// running: the same X.Y line, and older.
func Covers(fix, running string) bool {
	f, ok1 := parse(fix)
	r, ok2 := parse(running)
	if !ok1 || !ok2 || f.pre || f.major != r.major || f.minor != r.minor {
		return false
	}
	return r.patch < f.patch || (r.patch == f.patch && r.pre)
}

// NewerFix reports whether fix a is newer than fix b of the same line.
func NewerFix(a, b string) bool {
	va, ok1 := parse(a)
	vb, ok2 := parse(b)
	return ok1 && ok2 && va.patch > vb.patch
}
