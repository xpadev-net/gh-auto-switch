package procenv

import (
	"strings"
	"testing"
)

func TestWithGHHostReplacesHostAndStripsTokenEnv(t *testing.T) {
	got := WithGHHost([]string{
		"PATH=/bin",
		"GH_HOST=old.example",
		"GH_TOKEN=",
		"GITHUB_TOKEN=secret",
		"KEEP=yes",
	}, "github.com")
	want := []string{"PATH=/bin", "KEEP=yes", "GH_HOST=github.com"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q; all=%#v", i, got[i], want[i], got)
		}
	}
}

func TestWithTokenSetsHostSpecificVariableAndMarksIt(t *testing.T) {
	for host, name := range map[string]string{
		"github.com":      "GH_TOKEN",
		"corp.ghe.com":    "GH_TOKEN",
		"ghe.example.com": "GH_ENTERPRISE_TOKEN",
	} {
		env := map[string]string{}
		for _, e := range WithToken([]string{"GH_TOKEN=old"}, host, "tok") {
			k, v, _ := strings.Cut(e, "=")
			env[k] = v
		}
		lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
		if env[name] != "tok" || !IsInjected(name, "tok", lookup) {
			t.Fatalf("%s: env = %#v", host, env)
		}
		if IsInjected(name, "user-exported", lookup) {
			t.Fatalf("%s: a different token was treated as injected", host)
		}
	}
}
