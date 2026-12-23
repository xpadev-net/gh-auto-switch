package shellhook

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/xpadev-net/gh-auto-switch/internal/apperr"
)

// The Windows shim is a copy of this binary named gh.exe, so that programs which
// look for an executable find it and no batch file has to re-quote arguments.
// The marker file beside it tells the two apart. This file carries no build tag
// so that the replacement steps are tested on every platform.
const shimMarkerFile = "gh-auto-switch.shim"

// renameFile is replaced by tests to make a rename fail.
var renameFile = os.Rename

func writeShimExe(source, shimPath string) error {
	dir := filepath.Dir(shimPath)
	marker := filepath.Join(dir, shimMarkerFile)
	if _, err := os.Stat(shimPath); err == nil {
		if _, err := os.Stat(marker); err != nil {
			return apperr.New(apperr.InvalidArguments, "refusing to replace a gh that is not a gh-auto-switch shim: "+shimPath)
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return wrapShim(err)
	}
	in, err := os.Open(source)
	if err != nil {
		return wrapShim(err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, ".gh-*.tmp")
	if err != nil {
		return wrapShim(err)
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	_, err = io.Copy(tmp, in)
	if err == nil {
		err = os.Chmod(tmp.Name(), 0755)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return wrapShim(err)
	}
	if err := os.WriteFile(marker, nil, 0644); err != nil {
		return wrapShim(err)
	}
	// A running executable cannot be overwritten, but it can be renamed. The
	// name is unique because an earlier one may still be running. Remove the
	// ones that have finished.
	stale, _ := filepath.Glob(shimPath + ".*.old")
	for _, f := range stale {
		_ = os.Remove(f)
	}
	old := shimPath + "." + filepath.Base(tmp.Name()) + ".old"
	moved := true
	if err := renameFile(shimPath, old); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return wrapShim(err)
		}
		moved = false
	}
	if err := renameFile(tmp.Name(), shimPath); err != nil {
		if moved {
			if restoreErr := renameFile(old, shimPath); restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		}
		return wrapShim(err)
	}
	_ = os.Remove(old)
	return nil
}

func wrapShim(err error) error {
	return apperr.Wrap(apperr.InvalidArguments, "could not write shim: "+err.Error(), err)
}
