package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xpadev-net/gh-auto-switch/internal/apperr"
	"github.com/xpadev-net/gh-auto-switch/internal/config"
	"github.com/xpadev-net/gh-auto-switch/internal/ghadapter"
	"github.com/xpadev-net/gh-auto-switch/internal/gitremote"
	"github.com/xpadev-net/gh-auto-switch/internal/lock"
	"github.com/xpadev-net/gh-auto-switch/internal/matcher"
	"github.com/xpadev-net/gh-auto-switch/internal/output"
	"github.com/xpadev-net/gh-auto-switch/internal/parser"
	"github.com/xpadev-net/gh-auto-switch/internal/procenv"
	"github.com/xpadev-net/gh-auto-switch/internal/shellhook"
)

type globals struct {
	json    bool
	verbose bool
}

type resolved struct {
	cfg    config.Config
	remote parser.Remote
	match  matcher.Match
}

func Run(args []string, stdout, stderr io.Writer) int {
	code, err := run(args, stdout, stderr)
	if err == nil {
		return code
	}
	app := apperr.From(err)
	if globalsFromArgs(args).json {
		output.JSONError(stdout, app)
	} else {
		fmt.Fprintln(stderr, app.Message)
	}
	return apperr.ExitCode(app.Code)
}

func run(args []string, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 {
		return 1, apperr.New(apperr.InvalidArguments, "subcommand is required")
	}
	g, args := splitGlobals(args)
	if len(args) == 0 {
		return 1, apperr.New(apperr.InvalidArguments, "subcommand is required")
	}
	// Every subcommand, and every child it starts, must reach the real gh.
	if err := os.Setenv("PATH", shellhook.RemoveShimsFromPath(os.Getenv("PATH"))); err != nil {
		return 1, apperr.Wrap(apperr.InternalError, "could not set PATH", err)
	}
	switch args[0] {
	case "resolve":
		return cmdResolve(args[1:], g, stdout, stderr)
	case "switch":
		return cmdSwitch(args[1:], g, stdout, stderr)
	case "exec":
		return cmdExec(args[1:], g, stdout, stderr)
	case "shim":
		return cmdShim(args[1:], g, stdout, stderr)
	case "print-env":
		return cmdPrintEnv(args[1:], g, stdout, stderr)
	case "check":
		return cmdCheck(args[1:], g, stdout, stderr)
	case "init":
		return cmdInit(args[1:], g, stdout, stderr)
	case "install":
		return cmdInstall(args[1:], g, stdout, stderr)
	default:
		return 1, apperr.New(apperr.InvalidArguments, "unknown subcommand")
	}
}

func splitGlobals(args []string) (globals, []string) {
	var g globals
	out := make([]string, 0, len(args))
	afterDashDash := false
	for _, a := range args {
		if afterDashDash {
			out = append(out, a)
			continue
		}
		if a == "--" {
			afterDashDash = true
			out = append(out, a)
			continue
		}
		switch a {
		case "--json":
			g.json = true
		case "--verbose":
			g.verbose = true
		default:
			out = append(out, a)
		}
	}
	return g, out
}

func globalsFromArgs(args []string) globals {
	g, _ := splitGlobals(args)
	return g
}

func flagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func cmdResolve(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("resolve")
	remoteFlag := fs.String("remote", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid resolve arguments")
	}
	if *remoteFlag != "" && !config.ValidRemoteName(*remoteFlag) {
		return 1, apperr.New(apperr.InvalidArguments, "remote name is invalid")
	}
	r, err := resolve(*remoteFlag, g, stderr)
	if err != nil {
		return 1, err
	}
	res := resultFor(r, "resolved")
	if !r.match.Matched {
		if r.cfg.Defaults.OnUnmatched == "error" {
			return 4, apperr.New(apperr.UnmatchedRule, "no matching rule")
		}
		res.Action = "unmatched_noop"
	}
	writeResult(stdout, g, res)
	return 0, nil
}

func cmdSwitch(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("switch")
	remoteFlag := fs.String("remote", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid switch arguments")
	}
	if *remoteFlag != "" && !config.ValidRemoteName(*remoteFlag) {
		return 1, apperr.New(apperr.InvalidArguments, "remote name is invalid")
	}
	if err := ghadapter.CheckTokenEnv(); err != nil {
		return 3, err
	}
	r, err := resolve(*remoteFlag, g, stderr)
	if err != nil {
		if apperr.From(err).Code == apperr.NotGitRepository {
			return switchDefaultAccount(g, stdout)
		}
		return 1, err
	}
	if !r.match.Matched {
		if r.cfg.Defaults.OnUnmatched == "noop" {
			res := resultFor(r, "unmatched_noop")
			writeResult(stdout, g, res)
			return 0, nil
		}
		return 4, apperr.New(apperr.UnmatchedRule, "no matching rule")
	}
	l, err := lock.AcquireAuthStore(10 * time.Second)
	if err != nil {
		return 1, err
	}
	defer l.Release()
	action, err := ensureSwitched(r.remote.Host, r.match.Rule.Account)
	if err != nil {
		return 3, err
	}
	res := resultFor(r, action)
	writeResult(stdout, g, res)
	return 0, nil
}

func switchDefaultAccount(g globals, stdout io.Writer) (int, error) {
	cfg, _, err := config.Load()
	if err != nil {
		return 2, err
	}
	rule := config.DefaultRule(cfg)
	if rule == nil {
		return 1, apperr.New(apperr.NotGitRepository, "outside a git repository and no unconditional default: true rule configured")
	}
	l, err := lock.AcquireAuthStore(10 * time.Second)
	if err != nil {
		return 1, err
	}
	defer l.Release()
	action, err := ensureSwitched(rule.Host, rule.Account)
	if err != nil {
		return 3, err
	}
	res := output.Result{
		Host:    output.Ptr(rule.Host),
		Account: output.Ptr(rule.Account),
		Rule:    output.Ptr(rule.Name),
		Matched: true,
		Action:  action,
	}
	writeResult(stdout, g, res)
	return 0, nil
}

func cmdExec(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	idx := indexOf(args, "--")
	if idx < 0 {
		return 1, apperr.New(apperr.InvalidArguments, "exec requires -- before command")
	}
	pre, cmdArgs := args[:idx], args[idx+1:]
	fs := flagSet("exec")
	remoteFlag := fs.String("remote", "", "")
	allowUnmatched := fs.Bool("allow-unmatched", false, "")
	allowUnmatchedIfNoop := fs.Bool("allow-unmatched-if-noop", false, "")
	if err := fs.Parse(pre); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid exec arguments")
	}
	if *remoteFlag != "" && !config.ValidRemoteName(*remoteFlag) {
		return 1, apperr.New(apperr.InvalidArguments, "remote name is invalid")
	}
	if err := ghadapter.CheckTokenEnv(); err != nil {
		return 3, err
	}
	if len(cmdArgs) == 0 {
		return 1, apperr.New(apperr.ExecCommandEmpty, "exec command is empty")
	}
	r, err := resolve(*remoteFlag, g, stderr)
	if err != nil {
		// `exec -- gh ...` is the installed hook path. Preserve its outside-repo
		// default-account behavior without broadening arbitrary `exec -- <cmd>`.
		if apperr.From(err).Code == apperr.NotGitRepository && cmdArgs[0] == "gh" {
			return execDefaultAccount(cmdArgs, stdout, stderr)
		}
		return 1, err
	}
	if !r.match.Matched {
		allowByConfig := *allowUnmatchedIfNoop && r.cfg.Defaults.OnUnmatched == "noop"
		if !*allowUnmatched && !allowByConfig {
			return 4, apperr.New(apperr.UnmatchedRule, "no matching rule")
		}
		if modifiesAuthStore(cmdArgs) {
			return runAuthCommand(cmdArgs, r.remote.Host, stdout, stderr)
		}
		return runChild(cmdArgs, procenv.WithGHHost(os.Environ(), r.remote.Host), stdout, stderr)
	}
	return runChildWithAccount(cmdArgs, r.remote.Host, r.match.Rule.Account, stdout, stderr)
}

// cmdShim is what the installed gh shim runs. Every program that calls gh goes
// through it, so where there is no account to choose it runs gh untouched
// instead of failing as exec does.
func cmdShim(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] != "--" {
		return 1, apperr.New(apperr.InvalidArguments, "shim requires -- before gh arguments")
	}
	cmdArgs := append([]string{"gh"}, args[1:]...)
	// A token the user exported takes precedence, as it does in gh itself.
	if ghadapter.CheckTokenEnv() != nil {
		return runChild(cmdArgs, os.Environ(), stdout, stderr)
	}
	r, err := resolve("", g, stderr)
	if err != nil {
		switch apperr.From(err).Code {
		case apperr.NotGitRepository, apperr.RemoteNotFound:
		default:
			return 1, err
		}
		cfg, _, err := config.Load()
		if err != nil {
			return 2, err
		}
		if rule := config.DefaultRule(cfg); rule != nil {
			return runChildWithAccount(cmdArgs, rule.Host, rule.Account, stdout, stderr)
		}
		return runChild(cmdArgs, os.Environ(), stdout, stderr)
	}
	if !r.match.Matched {
		if r.cfg.Defaults.OnUnmatched != "noop" {
			return 4, apperr.New(apperr.UnmatchedRule, "no matching rule")
		}
		if modifiesAuthStore(cmdArgs) {
			return runAuthCommand(cmdArgs, r.remote.Host, stdout, stderr)
		}
		return runChild(cmdArgs, procenv.WithGHHost(os.Environ(), r.remote.Host), stdout, stderr)
	}
	return runChildWithAccount(cmdArgs, r.remote.Host, r.match.Rule.Account, stdout, stderr)
}

func execDefaultAccount(cmdArgs []string, stdout, stderr io.Writer) (int, error) {
	// Outside-repo fallback still needs config data to find the unconditional
	// default rule, so load it directly on this path.
	cfg, _, err := config.Load()
	if err != nil {
		return 2, err
	}
	rule := config.DefaultRule(cfg)
	if rule == nil {
		return 1, apperr.New(apperr.NotGitRepository, "outside a git repository and no unconditional default: true rule configured")
	}
	return runChildWithAccount(cmdArgs, rule.Host, rule.Account, stdout, stderr)
}

// runChildWithAccount runs the command with the account's token in its
// environment only, leaving the active account of the auth store untouched.
func runChildWithAccount(cmdArgs []string, host, account string, stdout, stderr io.Writer) (int, error) {
	if modifiesAuthStore(cmdArgs) {
		return runAuthCommand(cmdArgs, host, stdout, stderr)
	}
	token, err := accountToken(host, account)
	if err != nil {
		return 3, err
	}
	return runChild(cmdArgs, procenv.WithToken(os.Environ(), host, token), stdout, stderr)
}

// accountToken holds the auth store lock only while reading, not while the
// child runs.
func accountToken(host, account string) (string, error) {
	l, err := lock.AcquireAuthStore(10 * time.Second)
	if err != nil {
		return "", err
	}
	defer l.Release()
	st, err := ghadapter.StatusFor(host)
	if err != nil {
		return "", err
	}
	if err := ghadapter.EnsureAccount(st, account); err != nil {
		return "", err
	}
	return ghadapter.Token(host, account)
}

// modifiesAuthStore reports whether the command is a gh auth subcommand that
// writes the auth store. gh refuses these while a token is in the environment.
func modifiesAuthStore(cmdArgs []string) bool {
	if len(cmdArgs) == 0 || filepath.Base(cmdArgs[0]) != "gh" {
		return false
	}
	words := commandWords(cmdArgs[1:])
	if len(words) < 2 || words[0] != "auth" {
		return false
	}
	switch words[1] {
	case "login", "logout", "refresh", "switch":
		return true
	}
	return false
}

// commandWords drops flags to find the subcommand names the way gh does: a flag
// written without "=" takes the next argument as its value.
func commandWords(args []string) []string {
	var words []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
			continue
		}
		long := strings.HasPrefix(a, "--")
		if !strings.Contains(a, "=") && (long || len(a) == 2) {
			i++
		}
	}
	return words
}

// runAuthCommand runs a store-writing gh command as typed, under the lock.
func runAuthCommand(cmdArgs []string, host string, stdout, stderr io.Writer) (int, error) {
	l, err := lock.AcquireAuthStore(10 * time.Second)
	if err != nil {
		return 1, err
	}
	defer l.Release()
	return runChild(cmdArgs, procenv.WithGHHost(os.Environ(), host), stdout, stderr)
}

func cmdPrintEnv(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("print-env")
	remoteFlag := fs.String("remote", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid print-env arguments")
	}
	if *remoteFlag != "" && !config.ValidRemoteName(*remoteFlag) {
		return 1, apperr.New(apperr.InvalidArguments, "remote name is invalid")
	}
	r, err := resolve(*remoteFlag, g, stderr)
	if err != nil {
		return 1, err
	}
	if !r.match.Matched && r.cfg.Defaults.OnUnmatched == "error" {
		return 4, apperr.New(apperr.UnmatchedRule, "no matching rule")
	}
	if g.json {
		res := resultFor(r, "resolved")
		if !r.match.Matched {
			res.Action = "unmatched_noop"
		}
		writeResult(stdout, g, res)
		return 0, nil
	}
	fmt.Fprintf(stdout, "export GH_HOST='%s'\n", shellQuoteValue(r.remote.Host))
	return 0, nil
}

func cmdCheck(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("check")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid check arguments")
	}
	cfg, _, err := config.Load()
	if err != nil {
		return 2, err
	}
	if err := ghadapter.CheckTokenEnv(); err != nil {
		return 3, err
	}
	hosts := map[string]map[string]bool{}
	for _, r := range cfg.Rules {
		if hosts[r.Host] == nil {
			hosts[r.Host] = map[string]bool{}
		}
		hosts[r.Host][r.Account] = true
	}
	var problems []string
	problemCode := apperr.HostUnauthenticated
	for _, host := range sortedKeys(hosts) {
		st, err := ghadapter.StatusFor(host)
		if err != nil {
			app := apperr.From(err)
			problems = append(problems, host+": "+app.Message)
			problemCode = app.Code
			continue
		}
		for _, account := range sortedAccountKeys(hosts[host]) {
			if err := ghadapter.EnsureAccount(st, account); err != nil {
				app := apperr.From(err)
				problems = append(problems, host+"/"+account+": "+app.Message)
				if problemCode == apperr.HostUnauthenticated {
					problemCode = app.Code
				}
			}
		}
	}
	if len(problems) > 0 {
		return 3, apperr.New(problemCode, "check failed: "+strings.Join(problems, "; "))
	}
	res := output.Result{Matched: true, Action: "check_passed"}
	writeResult(stdout, g, res)
	return 0, nil
}

func cmdInit(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("init")
	force := fs.Bool("force", false, "")
	printOnly := fs.Bool("print", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid init arguments")
	}
	v, err := config.Init(*printOnly, *force)
	if err != nil {
		return 2, err
	}
	if *printOnly {
		if g.json {
			writeResult(stdout, g, output.Result{Matched: true, Action: "none"})
			return 0, nil
		}
		fmt.Fprint(stdout, v)
		return 0, nil
	}
	res := output.Result{Matched: true, Action: "init_created"}
	if g.json {
		writeResult(stdout, g, res)
	} else {
		fmt.Fprintf(stdout, "created: %s\n", v)
	}
	return 0, nil
}

func cmdInstall(args []string, g globals, stdout, stderr io.Writer) (int, error) {
	fs := flagSet("install")
	shellName := fs.String("shell", "", "")
	printOnly := fs.Bool("print", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1, apperr.New(apperr.InvalidArguments, "invalid install arguments")
	}
	paths, preview, err := shellhook.Install(shellhook.Options{Shell: *shellName, PrintOnly: *printOnly})
	if err != nil {
		return 1, err
	}
	if *printOnly {
		if g.json {
			writeResult(stdout, g, output.Result{Matched: true, Action: "none"})
			return 0, nil
		}
		fmt.Fprint(stdout, preview)
		return 0, nil
	}
	if g.json {
		writeResult(stdout, g, output.Result{Matched: true, Action: "install_created"})
		return 0, nil
	}
	for _, path := range paths {
		fmt.Fprintf(stdout, "installed: %s\n", path)
	}
	fmt.Fprintln(stdout, "open a new shell (and restart apps such as Claude Code) to apply")
	return 0, nil
}

func resolve(remoteFlag string, g globals, stderr io.Writer) (resolved, error) {
	cfg, _, err := config.Load()
	if err != nil {
		return resolved{}, err
	}
	remoteName := cfg.Defaults.Remote
	if remoteFlag != "" {
		remoteName = remoteFlag
	}
	raw, err := gitremote.RemoteURL(remoteName)
	if err != nil {
		return resolved{}, err
	}
	remote, err := parser.Parse(raw)
	if err != nil {
		return resolved{}, err
	}
	if g.verbose {
		fmt.Fprintf(stderr, "remote: %s\n", parser.MaskURL(raw))
		fmt.Fprintf(stderr, "normalized_remote: %s\n", remote.NormalizedURL)
	}
	return resolved{cfg: cfg, remote: remote, match: matcher.Resolve(cfg, remote)}, nil
}

func ensureSwitched(host, account string) (string, error) {
	st, err := ghadapter.StatusFor(host)
	if err != nil {
		return "", err
	}
	if err := ghadapter.EnsureAccount(st, account); err != nil {
		return "", err
	}
	if st.Active == account {
		return "none", nil
	}
	if err := ghadapter.Switch(host, account); err != nil {
		return "", err
	}
	st, err = ghadapter.StatusFor(host)
	if err != nil {
		return "", err
	}
	if st.Active != account {
		return "", apperr.New(apperr.GHSwitchFailed, "account did not become active after switch")
	}
	return "switched", nil
}

func resultFor(r resolved, action string) output.Result {
	res := output.Result{
		Host:    output.Ptr(r.remote.Host),
		Owner:   output.Ptr(r.remote.Owner),
		Repo:    output.Ptr(r.remote.Repo),
		Matched: r.match.Matched,
		Action:  action,
	}
	if r.remote.MaskedURLUser != "" {
		res.URLUser = output.Ptr(r.remote.MaskedURLUser)
	}
	if r.match.Matched {
		res.Account = output.Ptr(r.match.Rule.Account)
		res.Rule = output.Ptr(r.match.Rule.Name)
	}
	return res
}

func writeResult(stdout io.Writer, g globals, res output.Result) {
	if g.json {
		output.JSON(stdout, res)
	} else {
		output.HumanResult(stdout, res)
	}
}

func runChild(args, env []string, stdout, stderr io.Writer) (int, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return 1, apperr.Wrap(apperr.ExecSpawnFailed, "could not start exec command", err)
	}
	return 0, nil
}

func indexOf(xs []string, s string) int {
	for i, x := range xs {
		if x == s {
			return i
		}
	}
	return -1
}

func shellQuoteValue(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}

func sortedKeys(m map[string]map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedAccountKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
