package shellhook

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/xpadev-net/gh-auto-switch/internal/apperr"
)

// The shim is a copy of this binary named gh.exe, so that programs which look
// for an executable find it and no batch file has to re-quote arguments. The
// marker file beside it tells the two apart.
const shimMarkerFile = "gh-auto-switch.shim"

type scope struct {
	name    string
	dir     string
	root    registry.Key
	envPath string
}

// Install copies the shim and prepends its directory to PATH. Windows searches
// the machine PATH before the user PATH, so the scope follows where gh is
// installed: a shim in the user PATH could not override a machine-wide gh.
func Install(opts Options) ([]string, string, error) {
	if opts.Shell != "" {
		return nil, "", apperr.New(apperr.InvalidArguments, "--shell is not supported on Windows")
	}
	sc, err := detectScope()
	if err != nil {
		return nil, "", err
	}
	shimPath := filepath.Join(sc.dir, "gh.exe")
	if opts.PrintOnly {
		return nil, "scope: " + sc.name + "\nshim: " + shimPath + "\nprepend to " + sc.name + " PATH: " + sc.dir + "\n", nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, "", apperr.Wrap(apperr.InvalidArguments, "could not resolve gh-auto-switch path", err)
	}
	// Open the registry first so that a missing privilege changes nothing.
	key, err := registry.OpenKey(sc.root, sc.envPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, "", apperr.New(apperr.InvalidArguments, "gh is installed for all users; run install from an administrator prompt")
		}
		return nil, "", apperr.Wrap(apperr.InvalidArguments, "could not open the environment registry key", err)
	}
	defer key.Close()
	if err := writeShimExe(exe, shimPath); err != nil {
		return nil, "", err
	}
	if err := prependRegistryPath(key, sc.dir); err != nil {
		return nil, "", apperr.Wrap(apperr.InvalidArguments, "could not update PATH", err)
	}
	broadcastEnvironmentChange()
	return []string{shimPath, sc.name + " PATH"}, "", nil
}

func detectScope() (scope, error) {
	machine := scope{name: "system", root: registry.LOCAL_MACHINE, envPath: `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`}
	user := scope{name: "user", root: registry.CURRENT_USER, envPath: `Environment`}
	// Run has already removed shim directories from PATH.
	gh, err := exec.LookPath("gh")
	if err != nil {
		return scope{}, apperr.New(apperr.GHNotFound, "gh command not found")
	}
	machinePath, err := readPath(machine)
	if err != nil {
		return scope{}, apperr.Wrap(apperr.InvalidArguments, "could not read the system PATH", err)
	}
	if containsWinDir(machinePath, filepath.Dir(gh)) {
		base := os.Getenv("ProgramFiles")
		if base == "" {
			return scope{}, apperr.New(apperr.InvalidArguments, "ProgramFiles is not set")
		}
		machine.dir = filepath.Join(base, "gh-auto-switch", "shims")
		return machine, nil
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return scope{}, apperr.New(apperr.InvalidArguments, "LOCALAPPDATA is not set")
	}
	user.dir = filepath.Join(base, "gh-auto-switch", "shims")
	return user, nil
}

// readPath returns the PATH of a scope with %VAR% references expanded.
func readPath(sc scope) (string, error) {
	key, err := registry.OpenKey(sc.root, sc.envPath, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("Path")
	if err != nil {
		return "", err
	}
	return registry.ExpandString(value)
}

func prependRegistryPath(key registry.Key, dir string) error {
	value, kind, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return key.SetExpandStringValue("Path", dir)
	}
	if err != nil {
		return err
	}
	next := prependWinPath(value, dir)
	if kind == registry.SZ {
		return key.SetStringValue("Path", next)
	}
	return key.SetExpandStringValue("Path", next)
}

// broadcastEnvironmentChange lets Explorer pick up the new PATH without a
// sign-out. It is best effort.
func broadcastEnvironmentChange() {
	name, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	_, _, _ = proc.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(name)), smtoAbortIfHung, 5000, 0)
}

func writeShimExe(source, shimPath string) error {
	dir := filepath.Dir(shimPath)
	if _, err := os.Stat(shimPath); err == nil && !isShimDir(dir) {
		return apperr.New(apperr.InvalidArguments, "refusing to replace a gh that is not a gh-auto-switch shim: "+shimPath)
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
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return wrapShim(err)
	}
	if err := os.WriteFile(filepath.Join(dir, shimMarkerFile), nil, 0644); err != nil {
		return wrapShim(err)
	}
	// A running executable cannot be overwritten, but it can be renamed.
	old := shimPath + ".old"
	_ = os.Remove(old)
	if err := os.Rename(shimPath, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return wrapShim(err)
	}
	if err := os.Rename(tmp.Name(), shimPath); err != nil {
		return wrapShim(err)
	}
	_ = os.Remove(old)
	return nil
}

func wrapShim(err error) error {
	return apperr.Wrap(apperr.InvalidArguments, "could not write shim: "+err.Error(), err)
}

func isShimDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, shimMarkerFile))
	return err == nil
}

// ShimArgs turns the arguments of a process started as the gh.exe shim into the
// shim subcommand.
func ShimArgs(args []string) []string {
	exe, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Base(exe), "gh.exe") || !isShimDir(filepath.Dir(exe)) {
		return args
	}
	return append([]string{"shim", "--"}, args...)
}
