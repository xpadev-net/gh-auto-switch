package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xpadev-net/gh-auto-switch/internal/lock"
	"github.com/xpadev-net/gh-auto-switch/internal/shellhook"
)

func TestResolveJSONMasksTokenLikeURLUser(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-user
    host: github.com
    url_user: ghp_secret
    account: login
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "https://ghp_secret@github.com/org/repo.git"; exit 0; fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "resolve"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"url_user":"***"`) {
		t.Fatalf("token-like url_user not masked: %s", out.String())
	}
	if strings.Contains(out.String(), "ghp_secret") {
		t.Fatalf("raw token-like url_user leaked: %s", out.String())
	}
}

func TestPrintEnvAllowsUnmatchedNoop(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
defaults:
  on_unmatched: noop
rules:
  - name: other
    host: github.com
    owner: other
    account: user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"print-env"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if out.String() != "export GH_HOST='github.com'\n" {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestSwitchFailsWhenTokenEnvPresentBeforeUnmatched(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
defaults:
  on_unmatched: noop
rules:
  - name: other
    host: github.com
    owner: other
    account: user
`)
	t.Setenv("GH_TOKEN", "x")
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "switch"}, &out, &errOut)
	if code != 3 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"token_env_present"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestSwitchFailsWhenTokenEnvPresentEvenIfEmpty(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: user
`)
	t.Setenv("GH_TOKEN", "")
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "switch"}, &out, &errOut)
	if code != 3 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"token_env_present"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestSwitchUsesDefaultRuleOutsideGitRepository(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: github-default
    host: github.com
    default: true
    account: target
  - name: by-owner
    host: github.com
    owner: org
    account: org-user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 1; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$#" -eq 6 ] && [ "$1 $2 $3 $4 $5 $6" = "auth status --hostname github.com --json hosts" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"host":"github.com","login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "switch"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["host"] != "github.com" || got["account"] != "target" || got["rule"] != "github-default" {
		t.Fatalf("unexpected JSON result: %#v", got)
	}
	if got["owner"] != nil || got["repo"] != nil || got["matched"] != true || got["action"] != "none" {
		t.Fatalf("unexpected JSON result: %#v", got)
	}
}

func TestSwitchOutsideGitRepositoryFailsWithoutDefaultRule(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 1; fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "switch"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"not_git_repository"`) {
		t.Fatalf("stdout = %s", out.String())
	}
	if !strings.Contains(out.String(), "no unconditional default: true rule configured") {
		t.Fatalf("stdout missing default-rule message: %s", out.String())
	}
}

func TestExecUsesDefaultRuleOutsideGitRepository(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: github-default
    host: github.com
    default: true
    account: target
  - name: by-owner
    host: github.com
    owner: org
    account: org-user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 1; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$#" -eq 6 ] && [ "$1 $2 $3 $4 $5 $6" = "auth status --hostname github.com --json hosts" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"host":"github.com","login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
if [ "$*" = "auth token --hostname github.com --user target" ]; then echo tok-target; exit 0; fi
if [ "$1 $2" = "api user" ]; then
  if [ "$GH_HOST" != "github.com" ]; then exit 41; fi
  if [ "$GH_TOKEN" != "tok-target" ]; then exit 42; fi
  exit 9
fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"exec", "--", "gh", "api", "user"}, &out, &errOut)
	if code != 9 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
}

func TestExecOutsideGitRepositoryDoesNotFallbackForNonGHCommand(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: github-default
    host: github.com
    default: true
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	childRan := filepath.Join(tmp, "child-ran")
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 1; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
touch "`+childRan+`"
exit 0
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--", "child"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"not_git_repository"`) {
		t.Fatalf("stdout = %s", out.String())
	}
	if _, err := os.Stat(childRan); !os.IsNotExist(err) {
		t.Fatalf("child should not have run, stat err=%v", err)
	}
}

func TestExecOutsideGitRepositoryFailsForGHWithoutDefaultRule(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 1; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
exit 99
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--", "gh", "api", "user"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"not_git_repository"`) {
		t.Fatalf("stdout = %s", out.String())
	}
	if !strings.Contains(out.String(), "no unconditional default: true rule configured") {
		t.Fatalf("stdout missing default-rule message: %s", out.String())
	}
}

func TestPrintEnvJSONHonorsUnmatchedError(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: other
    host: github.com
    owner: other
    account: user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "print-env"}, &out, &errOut)
	if code != 4 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"unmatched_rule"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestExecPreservesChildJSONFlag(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
defaults:
  on_unmatched: noop
rules:
  - name: other
    host: github.com
    owner: other
    account: user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
printf '%s\n' "$@"
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"exec", "--allow-unmatched-if-noop", "--", "child", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if out.String() != "--json\n" {
		t.Fatalf("child args not preserved: %q", out.String())
	}
}

func TestExecAllowUnmatchedPreservesChildJSONFlag(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: other
    host: github.com
    owner: other
    account: user
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
printf '%s\n' "$@"
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"exec", "--allow-unmatched", "--", "child", "--json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if out.String() != "--json\n" {
		t.Fatalf("child args not preserved: %q", out.String())
	}
}

func TestSwitchCallsGHAuthSwitchWithHostAndUser(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	state := filepath.Join(tmp, "state")
	if err := os.WriteFile(state, []byte("current"), 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(tmp, "gh.log")
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
state="`+state+`"
log="`+logPath+`"
printf '%s|GH_HOST=%s\n' "$*" "$GH_HOST" >> "$log"
if [ "$#" -eq 6 ] && [ "$1 $2 $3 $4 $5 $6" = "auth status --hostname github.com --json hosts" ]; then
  active="$(cat "$state")"
  printf '{"hosts":{"github.com":[{"state":"success","active":%s,"host":"github.com","login":"current","tokenSource":"keyring"},{"state":"success","active":%s,"host":"github.com","login":"target","tokenSource":"keyring"}]}}\n' "$([ "$active" = current ] && echo true || echo false)" "$([ "$active" = target ] && echo true || echo false)"
  exit 0
fi
if [ "$1 $2 $3 $4 $5 $6" = "auth switch --hostname github.com --user target" ]; then
  echo target > "$state"
  exit 0
fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "switch"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"action":"switched"`) {
		t.Fatalf("stdout = %s", out.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(logData)
	if !strings.Contains(log, "auth switch --hostname github.com --user target|GH_HOST=github.com") {
		t.Fatalf("gh switch invocation not logged correctly:\n%s", log)
	}
}

func TestMatchedExecPropagatesChildExitAndGHHost(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$#" -eq 6 ] && [ "$1 $2 $3 $4 $5 $6" = "auth status --hostname github.com --json hosts" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"host":"github.com","login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
if [ "$*" = "auth token --hostname github.com --user target" ]; then echo tok-target; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
if [ "$GH_HOST" != "github.com" ]; then exit 41; fi
if [ "$GH_TOKEN" != "tok-target" ]; then exit 42; fi
exit 7
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"exec", "--", "child"}, &out, &errOut)
	if code != 7 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
}

func TestExecTokenEnvTakesPrecedenceOverEmptyCommand(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	t.Setenv("GH_TOKEN", "x")
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--"}, &out, &errOut)
	if code != 3 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"token_env_present"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestRemoteOverrideAppliesToResolveSwitchExecAndPrintEnv(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "resolve", args: []string{"--json", "resolve", "--remote", "upstream"}},
		{name: "switch", args: []string{"--json", "switch", "--remote", "upstream"}},
		{name: "exec", args: []string{"exec", "--remote", "upstream", "--", "child"}},
		{name: "print-env", args: []string{"print-env", "--remote", "upstream"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
			bin := filepath.Join(tmp, "bin")
			if err := os.Mkdir(bin, 0755); err != nil {
				t.Fatal(err)
			}
			gitLog := filepath.Join(tmp, "git.log")
			writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
printf '%s\n' "$*" >> "`+gitLog+`"
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- upstream" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
			writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$#" -eq 6 ] && [ "$1 $2 $3 $4 $5 $6" = "auth status --hostname github.com --json hosts" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"host":"github.com","login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
if [ "$*" = "auth token --hostname github.com --user target" ]; then echo tok-target; exit 0; fi
exit 1
`)
			writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
exit 0
`)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var out, errOut bytes.Buffer
			code := Run(tc.args, &out, &errOut)
			if code != 0 {
				t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
			}
			logData, err := os.ReadFile(gitLog)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(logData), "remote get-url -- upstream\n") {
				t.Fatalf("upstream remote not used; git log:\n%s", string(logData))
			}
		})
	}
}

func TestInvalidRemoteNameRejected(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "resolve", "--remote", "-x"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"invalid_arguments"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestExecUnmatchedWithoutAllowDoesNotRunChild(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: other
    host: github.com
    owner: other
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	childRan := filepath.Join(tmp, "child-ran")
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
touch "`+childRan+`"
exit 0
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--", "child"}, &out, &errOut)
	if code != 4 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if _, err := os.Stat(childRan); !os.IsNotExist(err) {
		t.Fatalf("child should not have run, stat err=%v", err)
	}
}

func TestExecUnmatchedNoopWithoutAllowDoesNotRunChild(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
defaults:
  on_unmatched: noop
rules:
  - name: other
    host: github.com
    owner: other
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	childRan := filepath.Join(tmp, "child-ran")
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	writeExe(t, filepath.Join(bin, "child"), `#!/bin/sh
touch "`+childRan+`"
exit 0
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--", "child"}, &out, &errOut)
	if code != 4 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if _, err := os.Stat(childRan); !os.IsNotExist(err) {
		t.Fatalf("child should not have run, stat err=%v", err)
	}
}

func TestArgumentErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
	}{
		{name: "missing subcommand", args: nil, code: 1},
		{name: "unknown subcommand", args: []string{"bogus"}, code: 1},
		{name: "unsupported option", args: []string{"resolve", "--bogus"}, code: 1},
		{name: "exec missing delimiter", args: []string{"exec", "child"}, code: 1},
		{name: "exec empty command", args: []string{"exec", "--"}, code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearTokenEnv(t)
			var out, errOut bytes.Buffer
			code := Run(append([]string{"--json"}, tc.args...), &out, &errOut)
			if code != tc.code {
				t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
			}
			if !strings.Contains(out.String(), `"error"`) {
				t.Fatalf("stdout missing JSON error: %s", out.String())
			}
		})
	}
}

func TestInstallWritesShimAndPathForAllShells(t *testing.T) {
	home := setInstallHome(t)
	old := "before\n\n# >>> gh-auto-switch hook >>>\ngh() { old; }\n# <<< gh-auto-switch hook <<<\nafter\n"
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte(old), 0644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var out, errOut bytes.Buffer
		if code := Run([]string{"install"}, &out, &errOut); code != 0 {
			t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
		}
	}
	shimDir := filepath.Join(home, ".local", "share", "gh-auto-switch", "shims")
	for _, name := range []string{".zshenv", ".zprofile", ".zshrc", ".bashrc", ".profile", ".config/fish/config.fish"} {
		got := readFile(t, filepath.Join(home, name))
		if strings.Count(got, "# >>> gh-auto-switch hook >>>") != 1 || !strings.Contains(got, shimDir) {
			t.Fatalf("%s: unexpected content:\n%s", name, got)
		}
	}
	zshrc := readFile(t, filepath.Join(home, ".zshrc"))
	if strings.Contains(zshrc, "gh() {") || !strings.HasPrefix(zshrc, "before\nafter\n\n# >>>") {
		t.Fatalf("old hook not replaced at the end:\n%s", zshrc)
	}
	info, err := os.Stat(filepath.Join(shimDir, "gh"))
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatalf("shim not executable: %v %v", info, err)
	}
	if got := shellhook.RemoveShimsFromPath(shimDir + ":/usr/bin"); got != "/usr/bin" {
		t.Fatalf("RemoveShimsFromPath() = %q", got)
	}
}

func TestInstallKeepsUsingExistingBashProfile(t *testing.T) {
	home := setInstallHome(t)
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"install", "--shell", "bash"}, &out, &errOut); code != 0 {
		t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(readFile(t, filepath.Join(home, ".bash_profile")), "gh-auto-switch hook") {
		t.Fatal(".bash_profile not updated")
	}
	for _, name := range []string{".profile", ".zshrc"} {
		if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should not exist: %v", name, err)
		}
	}
}

func TestInstallAlsoCoversHomeZshenvWithZDOTDIR(t *testing.T) {
	home := setInstallHome(t)
	zdot := filepath.Join(home, "zsh")
	t.Setenv("ZDOTDIR", zdot)
	var out, errOut bytes.Buffer
	if code := Run([]string{"install", "--shell", "zsh"}, &out, &errOut); code != 0 {
		t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
	}
	for _, path := range []string{filepath.Join(home, ".zshenv"), filepath.Join(zdot, ".zshenv"), filepath.Join(zdot, ".zshrc")} {
		if !strings.Contains(readFile(t, path), "gh-auto-switch hook") {
			t.Fatalf("%s not updated", path)
		}
	}
}

func TestInstallDoesNotWriteThroughPlantedTempSymlink(t *testing.T) {
	home := setInstallHome(t)
	shims := filepath.Join(home, ".local", "share", "gh-auto-switch", "shims")
	if err := os.MkdirAll(shims, 0755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(home, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(shims, "gh.tmp")); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"install"}, &out, &errOut); code != 0 {
		t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
	}
	if got := readFile(t, victim); got != "keep" {
		t.Fatalf("symlink target overwritten: %q", got)
	}
}

func setInstallHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	return home
}

func TestShimRunsRealGHUntouchedWhereExecWouldFail(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	shims := filepath.Join(tmp, "shims")
	for _, d := range []string{bin, shims} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeExe(t, filepath.Join(bin, "git"), "#!/bin/sh\nexit 1\n")
	writeExe(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho \"real $* token=$GH_TOKEN\"\n")
	// A shim that would recurse if it were not removed from PATH.
	writeExe(t, filepath.Join(shims, "gh"), "#!/bin/sh\n# gh-auto-switch shim\nexit 99\n")
	for _, token := range []string{"", "user-token"} {
		t.Setenv("PATH", shims+string(os.PathListSeparator)+bin+string(os.PathListSeparator)+"/usr/bin:/bin")
		if token != "" {
			t.Setenv("GH_TOKEN", token)
		}
		var out, errOut bytes.Buffer
		code := Run([]string{"shim", "--", "api", "--json"}, &out, &errOut)
		if code != 0 || out.String() != "real api --json token="+token+"\n" {
			t.Fatalf("Run() code=%d stdout=%q stderr=%s", code, out.String(), errOut.String())
		}
	}
}

func TestInstallRejectsUnsupportedShell(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "install", "--shell", "csh"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	if !strings.Contains(out.String(), `"code":"invalid_arguments"`) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestResolveUnmatchedNoopJSONUsesNulls(t *testing.T) {
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
defaults:
  on_unmatched: noop
rules:
  - name: other
    host: github.com
    owner: other
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$#" -eq 2 ] && [ "$1 $2" = "rev-parse --is-inside-work-tree" ]; then exit 0; fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3 $4" = "remote get-url -- origin" ]; then echo "git@github.com:org/repo.git"; exit 0; fi
exit 1
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "resolve"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s stdout=%s", code, errOut.String(), out.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["account"] != nil || got["rule"] != nil || got["url_user"] != nil {
		t.Fatalf("unresolved fields should be null: %#v", got)
	}
	if got["matched"] != false || got["action"] != "unmatched_noop" {
		t.Fatalf("unexpected JSON result: %#v", got)
	}
}

func TestExecInjectsTokenWithoutSwitching(t *testing.T) {
	logPath := setupExecRepo(t)
	child := filepath.Join(filepath.Dir(logPath), "bin", "child")
	writeExe(t, child, `#!/bin/sh
[ "$GH_TOKEN" = "tok-target" ] || exit 42
[ -n "$GH_AUTO_SWITCH_INJECTED" ] || exit 43
exit 0
`)
	var out, errOut bytes.Buffer
	if code := Run([]string{"exec", "--", "child"}, &out, &errOut); code != 0 {
		t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
	}
	log := readFile(t, logPath)
	if strings.Contains(log, "auth switch") {
		t.Fatalf("exec switched the active account:\n%s", log)
	}
	if strings.Contains(out.String()+errOut.String(), "tok-target") {
		t.Fatal("token leaked to output")
	}
}

func TestExecReleasesAuthStoreLockWhileChildRuns(t *testing.T) {
	dir := filepath.Dir(setupExecRepo(t))
	started := filepath.Join(dir, "started")
	release := filepath.Join(dir, "release")
	// The child gives up after about 10s so that a failing test cannot hang.
	writeExe(t, filepath.Join(dir, "bin", "child"), `#!/bin/sh
touch "`+started+`"
i=0
while [ ! -e "`+release+`" ]; do
  i=$((i+1))
  [ "$i" -lt 200 ] || exit 44
  sleep 0.05
done
`)
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Run([]string{"exec", "--", "child"}, &out, &errOut) }()
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case code := <-done:
			t.Fatalf("exec ended before the child started: code=%d stderr=%s", code, errOut.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	l, lockErr := lock.AcquireAuthStore(time.Second)
	l.Release()
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	code := <-done
	if lockErr != nil {
		t.Fatalf("auth store lock was held while the child ran: %v", lockErr)
	}
	if code != 0 {
		t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
	}
}

func TestExecDoesNotInjectTokenForAuthStoreCommands(t *testing.T) {
	for _, sub := range []string{"login", "logout", "refresh", "switch"} {
		t.Run(sub, func(t *testing.T) {
			logPath := setupExecRepo(t)
			var out, errOut bytes.Buffer
			if code := Run([]string{"exec", "--", "gh", "auth", sub}, &out, &errOut); code != 0 {
				t.Fatalf("Run() code=%d stderr=%s", code, errOut.String())
			}
			if log := readFile(t, logPath); log != "auth "+sub+"|GH_TOKEN=\n" {
				t.Fatalf("unexpected gh calls:\n%s", log)
			}
		})
	}
}

func TestExecDoesNotRunChildWhenTokenUnavailable(t *testing.T) {
	logPath := setupExecRepo(t)
	dir := filepath.Dir(logPath)
	writeExe(t, filepath.Join(dir, "bin", "gh"), `#!/bin/sh
if [ "$1 $2" = "auth status" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
exit 1
`)
	childRan := filepath.Join(dir, "child-ran")
	writeExe(t, filepath.Join(dir, "bin", "child"), "#!/bin/sh\ntouch '"+childRan+"'\n")
	var out, errOut bytes.Buffer
	code := Run([]string{"--json", "exec", "--", "child"}, &out, &errOut)
	if code != 3 || !strings.Contains(out.String(), `"code":"account_unavailable"`) {
		t.Fatalf("Run() code=%d stdout=%s", code, out.String())
	}
	if _, err := os.Stat(childRan); !os.IsNotExist(err) {
		t.Fatalf("child should not have run, stat err=%v", err)
	}
}

// setupExecRepo fakes a repository matched to "target" while "current" is the
// active account, and returns the path of the fake gh's call log.
func TestModifiesAuthStoreSkipsFlagsBeforeSubcommand(t *testing.T) {
	for args, want := range map[string]bool{
		"gh auth switch": true,
		"gh auth --hostname github.com switch --user target": true,
		"gh --hostname github.com auth switch --user target": true,
		"gh auth -h github.com login":                        true,
		"gh auth --hostname=github.com logout":               true,
		"/usr/bin/gh auth -hgithub.com refresh":              true,
		"gh auth token":                                      false,
		"gh auth --hostname switch status":                   false,
		"gh pr list --search auth switch":                    false,
		"git auth switch":                                    false,
	} {
		if got := modifiesAuthStore(strings.Fields(args)); got != want {
			t.Errorf("modifiesAuthStore(%q) = %v, want %v", args, got, want)
		}
	}
}

func setupExecRepo(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	writeConfig(t, tmp, `
version: 1
rules:
  - name: by-owner
    host: github.com
    owner: org
    account: target
`)
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ "$1" = "rev-parse" ]; then exit 0; fi
echo "git@github.com:org/repo.git"
`)
	logPath := filepath.Join(tmp, "gh.log")
	writeExe(t, filepath.Join(bin, "gh"), `#!/bin/sh
printf '%s|GH_TOKEN=%s\n' "$*" "$GH_TOKEN" >> "`+logPath+`"
if [ "$1 $2" = "auth status" ]; then
  printf '{"hosts":{"github.com":[{"state":"success","active":true,"login":"current","tokenSource":"keyring"},{"state":"success","active":false,"login":"target","tokenSource":"keyring"}]}}\n'
  exit 0
fi
if [ "$1 $2" = "auth token" ]; then echo tok-target; fi
exit 0
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", tmp)
	return logPath
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeConfig(t *testing.T, tmp, content string) {
	t.Helper()
	path := filepath.Join(tmp, "config.yml")
	if err := os.WriteFile(path, []byte(strings.TrimLeft(content, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHAUTOSWITCH_CONFIG", path)
	clearTokenEnv(t)
}

func writeExe(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
}

func clearTokenEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"} {
		old, ok := os.LookupEnv(name)
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func(name, old string, ok bool) func() {
			return func() {
				if ok {
					_ = os.Setenv(name, old)
				} else {
					_ = os.Unsetenv(name)
				}
			}
		}(name, old, ok))
	}
}
