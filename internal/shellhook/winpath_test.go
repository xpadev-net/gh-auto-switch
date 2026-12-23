package shellhook

import "testing"

func TestPrependWinPathMovesDirToFrontOnce(t *testing.T) {
	got := prependWinPath(`%SystemRoot%\system32;C:\Shims\;C:\gh`, `c:\shims`)
	want := `c:\shims;%SystemRoot%\system32;C:\gh`
	if got != want {
		t.Fatalf("prependWinPath() = %q, want %q", got, want)
	}
	if got := prependWinPath("", `C:\Shims`); got != `C:\Shims` {
		t.Fatalf("empty PATH: %q", got)
	}
}

func TestContainsWinDirIgnoresCaseQuotesAndTrailingSlash(t *testing.T) {
	path := `C:\Windows;"C:\Program Files\GitHub CLI\"`
	if !containsWinDir(path, `c:\program files\github cli`) {
		t.Fatal("machine install not detected")
	}
	for _, variant := range []string{`C:/Program Files/GitHub CLI`, `C:\Program Files\.\GitHub CLI`, `C:\Program Files\x\..\GitHub CLI`} {
		if !containsWinDir(variant, `C:\Program Files\GitHub CLI`) {
			t.Fatalf("%s not matched", variant)
		}
	}
	if !containsWinDir(`C:\Tools\..\..\Program Files\GitHub CLI`, `C:\Program Files\GitHub CLI`) {
		t.Fatal(".. removed the drive")
	}
	if !containsWinDir(`\\host\share\a\..\..\bin`, `\\host\share\bin`) {
		t.Fatal(".. removed the UNC share")
	}
	if !containsWinDir(`\\server\tools`, `\\server\tools\`) {
		t.Fatal("UNC share root with a trailing separator not matched")
	}
	if containsWinDir(`D:\Program Files\GitHub CLI`, `C:\Program Files\GitHub CLI`) {
		t.Fatal("drives were not compared")
	}
	if containsWinDir(path, `C:\Program Files`) {
		t.Fatal("parent directory matched")
	}
}
