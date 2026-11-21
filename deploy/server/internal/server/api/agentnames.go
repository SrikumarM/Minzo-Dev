// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// An uploaded agent file carries its version in its name, because the server cannot read the
// version out of the file: the binaries are built without ldflags, so go version -m reports
// "mod (devel)" (ADR 0058). The name is therefore trusted until an agent checks it: StageUpdate
// runs the new binary's version command and refuses a mismatch, keeping its old binary.
//
// The version grammar is one to four dotted numbers and an optional alphanumeric suffix, at most
// versionMax bytes. The suffix holds no dot on purpose: with one, minzo-client-linux-amd64-1.4.0-rc.1.tar.gz
// parses both as version 1.4.0-rc.1 of the package and as version 1.4.0-rc.1.tar.gz of the bare
// binary, and two readings of one name is how a file ends up stored as something it is not.
const versionPattern = `[0-9]+(?:\.[0-9]+){0,3}(?:-[0-9A-Za-z]+)?`

// versionMax is the longest version a name may carry.
const versionMax = 40

// scriptMax bounds an install script, which is read whole so its UTF-8 can be checked; a
// megabyte is far more than either script has ever needed.
const scriptMax = 1 << 20

// versionedFile is one of the five names a version may be uploaded under, with the platform it
// serves and the bytes it must start with. kind is "binary" (one per version and platform,
// self-update downloads it), "package" or "script".
type versionedFile struct {
	name           string // the unversioned name the same file is also served under
	os, arch, kind string
	magic          string // the bytes the file must start with, "" for UTF-8 text
	re             *regexp.Regexp
	prefix, suffix string
}

// versionedFiles is the whole set; every pattern is anchored on the complete name, so a name
// holding a path separator, a percent escape, a dot segment or anything else that is not in the
// grammar matches nothing and is refused before it reaches the bucket or the database.
var versionedFiles = buildVersionedFiles()

func buildVersionedFiles() []versionedFile {
	out := []versionedFile{
		{name: "minzo-client-linux-amd64", os: "linux", arch: "amd64", kind: "binary", magic: "\x7fELF",
			prefix: "minzo-client-linux-amd64-", suffix: ""},
		{name: "minzo-client-windows-amd64.exe", os: "windows", arch: "amd64", kind: "binary", magic: "MZ",
			prefix: "minzo-client-windows-amd64-", suffix: ".exe"},
		{name: "minzo-client-linux-amd64.tar.gz", os: "linux", arch: "amd64", kind: "package", magic: "\x1f\x8b",
			prefix: "minzo-client-linux-amd64-", suffix: ".tar.gz"},
		{name: "install-agent.sh", os: "linux", kind: "script",
			prefix: "install-agent-", suffix: ".sh"},
		{name: "install-agent.ps1", os: "windows", kind: "script",
			prefix: "install-agent-", suffix: ".ps1"},
	}
	for i := range out {
		out[i].re = regexp.MustCompile(`\A` + regexp.QuoteMeta(out[i].prefix) + `(` + versionPattern + `)` +
			regexp.QuoteMeta(out[i].suffix) + `\z`)
	}
	return out
}

// errUnknownName is the reason a name is not one of the five.
var errUnknownName = errors.New("unknown name")

// parseAgentFileName returns the file the name describes and the version it carries. It is the
// only way a name becomes a row or an object key.
func parseAgentFileName(name string) (versionedFile, string, error) {
	for _, f := range versionedFiles {
		m := f.re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		if len(m[1]) > versionMax {
			return versionedFile{}, "", fmt.Errorf("the version in %q is longer than %d characters", name, versionMax)
		}
		return f, m[1], nil
	}
	return versionedFile{}, "", errUnknownName
}

// agentFileNamesHelp lists the five accepted names, for an error message and the upload dialog.
func agentFileNamesHelp() string {
	names := make([]string, len(versionedFiles))
	for i, f := range versionedFiles {
		names[i] = f.prefix + "<version>" + f.suffix
	}
	return strings.Join(names, ", ")
}

// checkAgentFileBytes refuses a file whose first bytes are not what its name says it is: an ELF
// header for the Linux binary, MZ for the Windows one, the gzip header for the package, and valid
// UTF-8 for a script. It is a weak check by design -- it cannot tell one build from another, let
// alone a trustworthy one -- and the agent is what actually verifies a binary. br must be sized
// at least scriptMax+1, so a script's whole content can be peeked.
func checkAgentFileBytes(f versionedFile, br *bufio.Reader) error {
	if f.magic != "" {
		head, err := br.Peek(len(f.magic))
		if err != nil || string(head) != f.magic {
			return fmt.Errorf("a %s file must start with the %s header; this one does not", f.kind, magicName(f.magic))
		}
		return nil
	}
	head, _ := br.Peek(scriptMax + 1)
	if len(head) > scriptMax {
		return fmt.Errorf("an install script must be at most %d KiB", scriptMax>>10)
	}
	// An empty body is valid UTF-8, so it would otherwise reach the insert and break the size
	// check there as a 500.
	if len(head) == 0 {
		return errors.New("the file is empty")
	}
	if !utf8.Valid(head) {
		return errors.New("an install script must be valid UTF-8 text")
	}
	return nil
}

func magicName(magic string) string {
	switch magic {
	case "\x7fELF":
		return "ELF"
	case "MZ":
		return "Windows executable (MZ)"
	}
	return "gzip"
}
