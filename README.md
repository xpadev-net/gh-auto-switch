# gh-auto-switch

`gh-auto-switch` selects the GitHub CLI account for the current Git repository's remote URL. `switch` changes the active account; `exec` passes that account's token to a single command without changing it.

## Build

Install the latest version:

```bash
go install github.com/xpadev-net/gh-auto-switch/cmd/gh-auto-switch@master
```

Make sure your Go binary directory, usually `$(go env GOPATH)/bin`, is on `PATH`.

Build from a local checkout:

```bash
go build ./cmd/gh-auto-switch
```

### Windows

After `go install`, run `gh-auto-switch init`, edit the config, then run `gh-auto-switch install`. `install` copies the binary as a `gh.exe` shim and puts its directory at the front of `PATH`. Because Windows searches the system `PATH` before the user `PATH`, the scope follows where `gh` is installed:

| `gh` is on | Shim directory | `PATH` changed | Administrator |
|---|---|---|---|
| the system `PATH` (the MSI installer, default `winget`) | `%ProgramFiles%\gh-auto-switch\shims` | system | required |
| the user `PATH` only | `%LOCALAPPDATA%\gh-auto-switch\shims` | user | not needed |

A system install affects every user of the machine, and `gh` fails for users who have no config. Open a new terminal afterwards. The shim is a copy of the binary, so run `install` again after updating. `--shell` is not supported. To uninstall, remove the shim directory and its `PATH` entry. If you move `gh` from a system install to a user install, remove the old system shim as an administrator first, or it keeps taking precedence. `init` restricts the new config file to you, `SYSTEM`, and Administrators, but existing config permissions are not checked on Windows.

## Config

The default config path is `~/.config/ghautoswitch/config.yml`. Set `GHAUTOSWITCH_CONFIG` to use another path.

```yaml
version: 1

defaults:
  remote: origin
  on_unmatched: error
  on_unauthenticated: error

rules:
  - name: github-personal-by-url-user
    host: github.com
    url_user: your-login
    account: your-login

  - name: github-work-by-owner
    host: github.com
    owner: your-company
    account: work-login

  - name: github-default
    host: github.com
    default: true
    account: your-login
```

Set `default: true` on a rule to use it as the lowest-priority fallback for that host. More specific rules using `url_user`, `remote_url`, or `owner` still take precedence.

Outside a Git repository, `switch` and the installed `gh` shim use only an unconditional rule marked `default: true` as the account fallback. A bare host-only rule is not used for this outside-repository fallback.

Upgrade note: this is a breaking behavior change. If your config relied on a host-only rule (no `url_user` / `remote_url` / `owner`) as an outside-repository fallback, add `default: true` explicitly or outside-repository `switch` and direct `gh-auto-switch exec -- gh ...` calls will fail with `not_git_repository`. Calls through the installed shim run the real `gh` untouched when no unconditional default rule exists.

Config files must not be symlinks or, on macOS and Linux, group/world writable. Files created by `gh-auto-switch init` use `0600`; the default config directory uses `0700`.

## Commands

```bash
gh-auto-switch init
gh-auto-switch resolve
gh-auto-switch switch
gh-auto-switch switch --remote upstream
gh-auto-switch exec -- gh pr list
eval "$(gh-auto-switch print-env)"
gh-auto-switch check --json
gh-auto-switch install
gh-auto-switch install --shell fish --print
```

`print-env` only prints `GH_HOST`; it does not switch accounts. `switch` changes `gh` state for the target host but cannot change the parent shell environment.

`install` writes a `gh` shim to `~/.local/share/gh-auto-switch/shims` (under `XDG_DATA_HOME` if set) and puts that directory at the front of `PATH` for zsh (`.zshenv`, `.zprofile`, `.zshrc`, honoring `ZDOTDIR`, plus `~/.zshenv` when `ZDOTDIR` points elsewhere), bash (`.bashrc` and the login file), and fish (`config.fish`). Because the shim is an executable on `PATH`, it also applies to scripts, non-interactive shells, and tools that run `gh` themselves, such as Claude Code. Use `--shell` to limit it to one shell, or `--print` to preview without writing files. Run `init` and edit the config first, then open a new shell and restart running apps.

The shim affects every program that calls `gh` through `PATH`. It runs the real `gh` untouched when you have exported a token yourself, or when there is no repository remote and no unconditional `default: true` rule. In a repository that matches no rule it follows `on_unmatched`. A program that calls `gh` by absolute path, or whose `PATH` does not come from these files, bypasses the shim.

Running `install` again replaces the shell function that earlier versions installed. To uninstall, delete the marked blocks and the shim directory.

Outside a Git repository, the installed shim and direct `gh-auto-switch exec -- gh ...` run `gh` as the account of the first unconditional `default: true` rule when one is configured. This fallback is intentionally limited to `exec -- gh ...` and does not apply to other commands such as `exec -- /usr/bin/gh ...`. `--allow-unmatched` only applies after a repository remote has been resolved; outside a Git repository there is no remote host to pass through unswitched.

## Authentication Notes

`switch`, `exec`, and `check` fail closed when `GH_TOKEN`, `GITHUB_TOKEN`, `GH_ENTERPRISE_TOKEN`, or `GITHUB_ENTERPRISE_TOKEN` is set, except for a token that `exec` itself injected (see below). `GH_CONFIG_DIR` is inherited by subprocesses, so it affects which `gh` authentication store is inspected and switched.

`exec` reads the matched account's token with `gh auth token --user` and sets it only in the child process: `GH_TOKEN` for `github.com` and `*.ghe.com`, `GH_ENTERPRISE_TOKEN` for other hosts. The active account is not changed, so a plain `git push` afterwards still uses whatever account was already active. Run `gh-auto-switch switch` if you want to change it.

The token is visible to the child and everything it starts, including `gh` extensions, aliases, editors, and shells, even if they move to another repository. Do not log the environment of such processes. A nested `gh-auto-switch` recognizes the injected token through `GH_AUTO_SWITCH_INJECTED` and resolves the account again. The token is not tied to the host it came from. A child that targets another host (with `--hostname`, `-R`, or a full URL) sends it there: `GH_ENTERPRISE_TOKEN` goes to any host other than `github.com` and `*.ghe.com`, including one you never logged in to, and `GH_TOKEN` goes to any `*.ghe.com` host.

`gh auth login`, `logout`, `refresh`, and `switch` run through `exec` as typed, with no token and no account selection, because they write the authentication store.

`gh-auto-switch` takes no lock of its own. `exec` and the shim read the token by account name, so a concurrent `gh auth switch` does not change which account they use, and `gh` serializes its own token refreshes. Commands allowed through as unmatched use the active account and can be affected by a concurrent switch.
