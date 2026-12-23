// Package shellhook installs a `gh` shim and puts it on PATH. A shim on PATH,
// unlike a shell function, also applies to scripts, non-interactive shells, and
// wrappers that execute gh themselves.
package shellhook

import (
	"os"
	"path/filepath"
	"strings"
)

type Options struct {
	// Shell limits the install to one shell. Empty means all of them. It is not
	// supported on Windows.
	Shell     string
	PrintOnly bool
}

// RemoveShimsFromPath returns path without the directories that hold a shim, so
// that gh-auto-switch and its children find the real gh instead of recursing.
func RemoveShimsFromPath(path string) string {
	var keep []string
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !isShimDir(dir) {
			keep = append(keep, dir)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}
