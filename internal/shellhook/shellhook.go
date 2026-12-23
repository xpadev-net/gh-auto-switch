// Package shellhook installs a `gh` shim and puts it on PATH. A shim on PATH,
// unlike a shell function, also applies to scripts, non-interactive shells, and
// wrappers that execute gh themselves.
package shellhook

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/xpadev-net/gh-auto-switch/internal/apperr"
)

const (
	beginMarker = "# >>> gh-auto-switch hook >>>"
	endMarker   = "# <<< gh-auto-switch hook <<<"
	shimMarker  = "# gh-auto-switch shim"
)

type Shell string

const (
	Bash Shell = "bash"
	Zsh  Shell = "zsh"
	Fish Shell = "fish"
)

type Options struct {
	// Shell limits the install to one shell. Empty means all of them.
	Shell     string
	PrintOnly bool
}

// Install writes the shim and the PATH blocks. It returns the written paths, or
// with PrintOnly the text that would be written.
func Install(opts Options) ([]string, string, error) {
	shells, err := selectShells(opts.Shell)
	if err != nil {
		return nil, "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", apperr.Wrap(apperr.InvalidArguments, "could not resolve home directory", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, "", apperr.Wrap(apperr.InvalidArguments, "could not resolve gh-auto-switch path", err)
	}
	dir := shimDir(home)
	shimPath := filepath.Join(dir, "gh")
	if opts.PrintOnly {
		out := "# " + shimPath + "\n" + shimScript(exe)
		for _, sh := range shells {
			out += "\n# " + string(sh) + "\n" + Snippet(sh, dir)
		}
		return nil, out, nil
	}
	if err := writeShim(shimPath, shimScript(exe)); err != nil {
		return nil, "", err
	}
	written := []string{shimPath}
	for _, sh := range shells {
		for _, path := range configPaths(sh, home) {
			if err := installTo(path, Snippet(sh, dir)); err != nil {
				return nil, "", err
			}
			written = append(written, path)
		}
	}
	return written, "", nil
}

func selectShells(name string) ([]Shell, error) {
	switch name {
	case "":
		return []Shell{Zsh, Bash, Fish}, nil
	case "bash", "zsh", "fish":
		return []Shell{Shell(name)}, nil
	default:
		return nil, apperr.New(apperr.InvalidArguments, "shell must be bash, zsh, or fish")
	}
}

func shimDir(home string) string {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(data, "gh-auto-switch", "shims")
}

// configPaths lists the files that need the PATH block. Zsh and bash need more
// than one: non-interactive and login shells read different files, and macOS
// reorders PATH between .zshenv and .zprofile.
func configPaths(sh Shell, home string) []string {
	switch sh {
	case Zsh:
		dir := os.Getenv("ZDOTDIR")
		if dir == "" {
			dir = home
		}
		paths := []string{filepath.Join(dir, ".zshenv"), filepath.Join(dir, ".zprofile"), filepath.Join(dir, ".zshrc")}
		// A zsh started without ZDOTDIR reads only ~/.zshenv, even when that
		// file is what sets ZDOTDIR.
		if filepath.Clean(dir) != filepath.Clean(home) {
			paths = append(paths, filepath.Join(home, ".zshenv"))
		}
		return paths
	case Bash:
		// Creating .bash_profile would hide an existing .profile, so use the
		// login file bash already reads.
		login := filepath.Join(home, ".profile")
		for _, name := range []string{".bash_profile", ".bash_login"} {
			if p := filepath.Join(home, name); exists(p) {
				login = p
				break
			}
		}
		return []string{filepath.Join(home, ".bashrc"), login}
	default:
		return []string{filepath.Join(home, ".config", "fish", "config.fish")}
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Snippet is the block that moves the shim directory to the front of PATH.
func Snippet(sh Shell, dir string) string {
	var line string
	if sh == Fish {
		q := "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(dir) + "'"
		line = "set -gx PATH " + q + " (string match -v -- " + q + " $PATH)"
	} else {
		q := shQuote(dir)
		line = `[ "${PATH%%:*}" = ` + q + ` ] || export PATH=` + q + `":$PATH"`
	}
	return beginMarker + "\n" + line + "\n" + endMarker + "\n"
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shimScript(exe string) string {
	return "#!/bin/sh\n" + shimMarker + "\nexec " + shQuote(exe) + " shim -- \"$@\"\n"
}

// RemoveShimsFromPath returns path without the directories that hold a shim, so
// that gh-auto-switch and its children find the real gh instead of recursing.
func RemoveShimsFromPath(path string) string {
	var keep []string
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !isShim(filepath.Join(dir, "gh")) {
			keep = append(keep, dir)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

func isShim(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	return strings.Contains(string(head[:n]), "\n"+shimMarker+"\n")
}

func writeShim(path, script string) error {
	if _, err := os.Lstat(path); err == nil && !isShim(path) {
		return apperr.New(apperr.InvalidArguments, "refusing to replace a gh that is not a gh-auto-switch shim: "+path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not create shim directory", err)
	}
	// A new file with a unique name cannot follow a planted symlink or collide
	// with a concurrent install.
	f, err := os.CreateTemp(filepath.Dir(path), ".gh-*.tmp")
	if err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not create shim", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op once renamed
	_, err = f.WriteString(script)
	if err == nil {
		err = f.Chmod(0755)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not write shim", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not write shim", err)
	}
	return nil
}

func installTo(path, snippet string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not create shell config directory", err)
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return apperr.Wrap(apperr.InvalidArguments, "could not read shell config file", err)
	}
	next, err := upsertBlock(string(data), snippet)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(next), 0644); err != nil {
		return apperr.Wrap(apperr.InvalidArguments, "could not write shell config file", err)
	}
	return nil
}

// upsertBlock drops any earlier managed block and appends snippet at the end, so
// that later PATH changes in the file do not move the shim back.
func upsertBlock(content, snippet string) (string, error) {
	begin := strings.Index(content, beginMarker)
	end := strings.Index(content, endMarker)
	if begin >= 0 || end >= 0 {
		if begin < 0 || end < 0 || end < begin {
			return "", apperr.New(apperr.InvalidArguments, "existing gh-auto-switch hook block is malformed")
		}
		end += len(endMarker)
		if end < len(content) && content[end] == '\r' {
			end++
		}
		if end < len(content) && content[end] == '\n' {
			end++
		}
		before := content[:begin]
		// Also drop the blank line that was added in front of the block.
		if strings.HasSuffix(before, "\n\n") {
			before = before[:len(before)-1]
		}
		content = before + content[end:]
	}
	if content == "" {
		return snippet, nil
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + "\n" + snippet, nil
}
