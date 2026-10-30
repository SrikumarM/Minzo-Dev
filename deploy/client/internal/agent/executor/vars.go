// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
)

// variables holds a job's variables by lower-cased name, so lookup ignores case and a later set
// replaces an earlier one whatever its case (KTD9).
type variables map[string]*variable

type variable struct {
	name   string // as last set
	value  string
	secret bool
}

// set sets name to value. A name once secret stays secret; set reports whether it is.
func (vs variables) set(name, value string, secret bool) bool {
	k := strings.ToLower(name)
	if old, ok := vs[k]; ok && old.secret {
		secret = true
	}
	vs[k] = &variable{name: name, value: value, secret: secret}
	return secret
}

func (vs variables) get(name string) (string, bool) {
	v, ok := vs[strings.ToLower(name)]
	if !ok {
		return "", false
	}
	return v.value, true
}

// values returns every variable by name, for step conditions.
func (vs variables) values() map[string]string {
	out := make(map[string]string, len(vs))
	for _, v := range vs {
		out[v.name] = v.value
	}
	return out
}

// predefinedPrefixes are the variable names task.setvariable refuses (R44); System.Debug is
// the one predefined name a step may set.
var predefinedPrefixes = []string{"agent.", "build.", "system.", "pipeline.", "environment.", "strategy.", "resources."}

// predefinedVariable reports whether name is a predefined name task.setvariable may not set.
func predefinedVariable(name string) bool {
	k := strings.ToLower(name)
	return k != "system.debug" && slices.ContainsFunc(predefinedPrefixes, func(p string) bool { return strings.HasPrefix(k, p) })
}

// envName maps a variable name to its environment variable: upper-cased, with every character
// other than A-Z, 0-9 and _ replaced by _ (R5).
func envName(name string) string {
	b := []byte(strings.ToUpper(name))
	for i, c := range b {
		if !('A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

// envDenied are environment variables a variable is never mapped onto, because they make shells,
// interpreters, git and docker run code or send traffic elsewhere; a step's env: still sets them
// (KTD9). envNameDenied adds the LD_, DYLD_, GIT_ and DOCKER_ names.
var envDenied = map[string]bool{
	"PATH": true, "PATHEXT": true, "COMSPEC": true, "BASH_ENV": true, "ENV": true, "SHELLOPTS": true,
	"BASHOPTS": true, "PS4": true, "NODE_OPTIONS": true, "NODE_TLS_REJECT_UNAUTHORIZED": true,
	"NODE_EXTRA_CA_CERTS": true, "PYTHONSTARTUP": true, "PYTHONWARNINGS": true, "PYTHONPATH": true,
	"PYTHONHOME": true, "BROWSER": true, "PERL5OPT": true, "PERL5LIB": true, "RUBYOPT": true,
	"JAVA_TOOL_OPTIONS": true, "_JAVA_OPTIONS": true, "JDK_JAVA_OPTIONS": true, "PSMODULEPATH": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true, "SSL_CERT_FILE": true,
	"SSL_CERT_DIR": true, "CURL_CA_BUNDLE": true, "REQUESTS_CA_BUNDLE": true,
}

func envNameDenied(n string) bool {
	return envDenied[n] || strings.HasPrefix(n, "LD_") || strings.HasPrefix(n, "DYLD_") || strings.HasPrefix(n, "GIT_") ||
		strings.HasPrefix(n, "DOCKER_")
}

// environ builds a step's process environment (R5): base, then every non-secret variable mapped by
// envName in name order (so a collision resolves the same way every time, last wins), then
// stepEnv, then paths prepended to PATH, the last prepend first. It returns the denied names
// a variable was not mapped onto.
func environ(base []string, vs variables, stepEnv map[string]string, paths []string) (env, skipped []string) {
	out := map[string]string{} // folded name -> NAME=value
	put := func(k, v string) { out[foldEnv(k)] = k + "=" + v }
	for _, kv := range base {
		if k, v, _ := strings.Cut(kv, "="); k != "" {
			put(k, v)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(vs)) {
		v := vs[k]
		if v.secret {
			continue
		}
		n := envName(v.name)
		if envNameDenied(n) {
			if e, set := stepEnv[n]; !set || e != v.value { // no warning when the env holds the value anyway
				skipped = append(skipped, n)
			}
			continue
		}
		put(n, v.value)
	}
	for _, k := range slices.Sorted(maps.Keys(stepEnv)) {
		put(k, stepEnv[k])
	}
	if len(paths) > 0 {
		k, cur := "PATH", ""
		if kv, ok := out[foldEnv("PATH")]; ok {
			k, cur, _ = strings.Cut(kv, "=")
		}
		for _, p := range paths {
			if cur != "" {
				p += string(os.PathListSeparator) + cur
			}
			cur = p
		}
		put(k, cur)
	}
	return slices.Sorted(maps.Values(out)), skipped
}

// foldEnv is the key environment names are compared by: Windows ignores their case.
func foldEnv(k string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(k)
	}
	return k
}
