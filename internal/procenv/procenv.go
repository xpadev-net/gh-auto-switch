package procenv

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

var TokenEnvNames = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

// injectedMarker records which token variable exec set, so that a nested
// gh-auto-switch can tell it apart from a token the user exported.
const injectedMarker = "GH_AUTO_SWITCH_INJECTED"

// TokenEnvName returns the variable gh reads the token for host from.
func TokenEnvName(host string) string {
	h := strings.ToLower(host)
	if h == "github.com" || h == "github.localhost" || strings.HasSuffix(h, ".ghe.com") {
		return "GH_TOKEN"
	}
	return "GH_ENTERPRISE_TOKEN"
}

// WithToken is WithGHHost plus the token for host.
func WithToken(env []string, host, token string) []string {
	name := TokenEnvName(host)
	return append(WithGHHost(env, host), name+"="+token, injectedMarker+"="+fingerprint(name, token))
}

// IsInjected reports whether name=value was set by WithToken. lookup reads the
// same environment that the variable came from.
func IsInjected(name, value string, lookup func(string) (string, bool)) bool {
	marker, ok := lookup(injectedMarker)
	return ok && marker == fingerprint(name, value)
}

func fingerprint(name, value string) string {
	sum := sha256.Sum256([]byte(name + "=" + value))
	return hex.EncodeToString(sum[:])
}

func WithGHHost(env []string, host string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if strings.HasPrefix(e, "GH_HOST=") || strings.HasPrefix(e, injectedMarker+"=") || isTokenEnv(e) {
			continue
		}
		out = append(out, e)
	}
	return append(out, "GH_HOST="+host)
}

func isTokenEnv(entry string) bool {
	for _, name := range TokenEnvNames {
		if strings.HasPrefix(entry, name+"=") {
			return true
		}
	}
	return false
}
