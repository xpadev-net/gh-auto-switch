package shellhook

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteShimExeKeepsOldShimWhenReplaceFails(t *testing.T) {
	tmp := t.TempDir()
	source := filepath.Join(tmp, "source")
	shim := filepath.Join(tmp, "shims", "gh.exe")
	write := func(content string) {
		if err := os.WriteFile(source, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		got, err := os.ReadFile(shim)
		if err != nil || string(got) != want {
			t.Fatalf("shim = %q, %v; want %q", got, err, want)
		}
	}
	write("v1")
	if err := writeShimExe(source, shim); err != nil {
		t.Fatal(err)
	}
	check("v1")

	write("v2")
	t.Cleanup(func() { renameFile = os.Rename })
	renameFile = func(from, to string) error {
		if strings.HasSuffix(from, ".tmp") {
			return errors.New("injected")
		}
		return os.Rename(from, to)
	}
	if err := writeShimExe(source, shim); err == nil {
		t.Fatal("writeShimExe() succeeded")
	}
	check("v1")

	renameFile = os.Rename
	if err := writeShimExe(source, shim); err != nil {
		t.Fatal(err)
	}
	check("v2")
}

func TestWriteShimExeRefusesForeignGH(t *testing.T) {
	tmp := t.TempDir()
	shim := filepath.Join(tmp, "gh.exe")
	if err := os.WriteFile(shim, []byte("real"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeShimExe(shim, shim); err == nil {
		t.Fatal("writeShimExe() replaced a gh without a marker")
	}
}
