package shellhook

import (
	"path"
	"strings"
)

// These helpers edit Windows PATH values. They carry no build tag so that they
// are tested on every platform.

// prependWinPath moves dir to the front of a ;-separated PATH value, leaving the
// other entries, including unexpanded %VAR% ones, as they were.
func prependWinPath(value, dir string) string {
	out := []string{dir}
	for _, e := range strings.Split(value, ";") {
		if e != "" && !sameWinDir(e, dir) {
			out = append(out, e)
		}
	}
	return strings.Join(out, ";")
}

func containsWinDir(value, dir string) bool {
	for _, e := range strings.Split(value, ";") {
		if e != "" && sameWinDir(e, dir) {
			return true
		}
	}
	return false
}

func sameWinDir(a, b string) bool {
	// filepath.Clean is not used so that this behaves the same on every platform.
	return strings.EqualFold(normalizeWinDir(a), normalizeWinDir(b))
}

// normalizeWinDir cleans a directory without letting ".." climb out of its drive
// or UNC share, as Windows does.
func normalizeWinDir(s string) string {
	s = strings.ReplaceAll(strings.Trim(s, `"`), `\`, "/")
	volume := ""
	switch {
	case len(s) >= 2 && s[1] == ':':
		volume = s[:2]
	case strings.HasPrefix(s, "//"):
		parts := strings.SplitN(s[2:], "/", 3)
		volume = "//" + strings.Join(parts[:min(2, len(parts))], "/")
	}
	rest := s[len(volume):]
	if rest == "" {
		return volume
	}
	// Clean keeps the slash only for a root, with or without which it is the same directory.
	return volume + strings.TrimSuffix(path.Clean(rest), "/")
}
