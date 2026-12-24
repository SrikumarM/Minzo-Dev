// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// copier is the machine as this task sees it, so the logic runs with a fake on any OS.
type copier interface {
	// Stat reports whether something is at path, and whether it is a folder.
	Stat(path string) (exists, isDir bool, err error)
	// Robocopy runs robocopy.exe with args, each its own argument, and returns its exit code and its output.
	Robocopy(args []string) (code int, out string, err error)
}

// options are the checked inputs.
type options struct {
	source, destination          string
	mirror, recurse              bool
	files, excludeFiles, exclDir []string
	retries, wait, threads       int
}

func run(r *task.Run, c copier) error {
	o, err := inputs()
	if err != nil {
		return err
	}
	if exists, isDir, err := c.Stat(o.source); err != nil {
		return fmt.Errorf("the input source is %q, which cannot be read: %w", o.source, err)
	} else if !exists {
		return fmt.Errorf("the input source is %q, but no folder is there", o.source)
	} else if !isDir {
		return fmt.Errorf("the input source is %q, which is a file, not a folder", o.source)
	}
	if exists, isDir, err := c.Stat(o.destination); err != nil {
		return fmt.Errorf("the input destination is %q, which cannot be read: %w", o.destination, err)
	} else if exists && !isDir {
		return fmt.Errorf("the input destination is %q, which is a file, not a folder", o.destination)
	}
	mode := "copy"
	if o.mirror {
		mode = "mirror"
	}
	task.Log("%s %s to %s", map[bool]string{false: "Copying", true: "Mirroring"}[o.mirror], o.source, o.destination)
	code, out, err := c.Robocopy(o.args(r.CheckOnly))
	if err != nil {
		return err
	}
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if l = strings.TrimRight(l, " \t"); strings.TrimSpace(l) != "" {
			task.Log("%s", l)
		}
	}
	if code >= 8 {
		return fmt.Errorf("robocopy.exe ended with exit code %d: %s%s", code, map[bool]string{
			false: "some files or folders could not be copied", true: "it could not run the copy at all (check the paths and the agent's rights)",
		}[code&16 != 0], errorLines(out))
	}
	s, parsed := summary(out)
	if !parsed {
		task.Warning("the robocopy summary could not be read; changed is taken from its exit code alone")
	}
	copied := code&1 != 0 || s.dirs[colCopied] > 0
	extras := code&2 != 0 || s.dirs[colExtras] > 0 || s.files[colExtras] > 0
	r.Changed = copied || o.mirror && extras
	would := map[bool]string{false: "", true: "Would "}[r.CheckOnly]
	if copied {
		task.Log("%s%s %d files (%d bytes) and %s %d folders", would, verb(r.CheckOnly, "copy", "Copied"), s.files[colCopied], s.bytes[colCopied],
			verb(r.CheckOnly, "create", "created"), s.dirs[colCopied])
	}
	if extras {
		if o.mirror {
			task.Log("%s%s %d files and %d folders that the source does not have", would, verb(r.CheckOnly, "delete", "Deleted"), s.files[colExtras], s.dirs[colExtras])
		} else {
			task.Log("The destination holds %d files and %d folders that the source does not have; mode %s keeps them", s.files[colExtras], s.dirs[colExtras], mode)
		}
	}
	if code&4 != 0 {
		task.Warning("robocopy found names that are a file on one side and a folder on the other; it left them as they are (see the MISMATCH lines)")
	}
	return nil
}

func verb(checkOnly bool, would, did string) string {
	if checkOnly {
		return would
	}
	return did
}

// errorLines picks robocopy's error lines, which hold an error number as (0x...), to put in the step's error.
func errorLines(out string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if strings.Contains(l, "(0x") && len(lines) < 3 {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return ": " + strings.Join(lines, "; ")
}

func inputs() (options, error) {
	var o options
	var err error
	if o.source, err = folder("source"); err != nil {
		return o, err
	}
	if o.destination, err = folder("destination"); err != nil {
		return o, err
	}
	mode, err := task.Choice("mode", "copy", "mirror")
	if err != nil {
		return o, err
	}
	o.mirror = mode == "mirror"
	if o.files, err = patterns("files"); err != nil {
		return o, err
	}
	if len(o.files) == 0 {
		o.files = []string{"*.*"}
	}
	if o.excludeFiles, err = patterns("excludeFiles"); err != nil {
		return o, err
	}
	for _, d := range task.List("excludeDirs") {
		if strings.ContainsAny(d, `\/:`) && !strings.HasPrefix(d, "/") && !strings.HasPrefix(d, "-") {
			p, err := winPath("excludeDirs", d)
			if err != nil {
				return o, err
			}
			o.exclDir = append(o.exclDir, p)
		} else {
			if err := pattern("excludeDirs", d); err != nil {
				return o, err
			}
			o.exclDir = append(o.exclDir, d)
		}
	}
	recurse, set, err := task.Bool("recurse")
	if err != nil {
		return o, err
	}
	o.recurse = recurse || !set
	if o.retries, err = intIn("retries", 1, 0, 100); err != nil {
		return o, err
	}
	if o.wait, err = intIn("wait", 1, 0, 600); err != nil {
		return o, err
	}
	if task.Input("multithread") != "" {
		if o.threads, err = intIn("multithread", 0, 1, 128); err != nil {
			return o, err
		}
	}
	if o.mirror && !o.recurse {
		return o, fmt.Errorf("the inputs mode and recurse conflict: mirror always includes subfolders, so set recurse to true or use mode copy")
	}
	src, dst := strings.ToLower(o.source), strings.ToLower(o.destination)
	switch {
	case src == dst:
		return o, fmt.Errorf("the inputs source and destination are the same folder, %s", o.source)
	case inside(dst, src):
		return o, fmt.Errorf("the input destination %s is inside the source %s; robocopy would copy the copy again", o.destination, o.source)
	case inside(src, dst):
		return o, fmt.Errorf("the input destination %s holds the source %s; a copy into it could overwrite or delete the source", o.destination, o.source)
	case root(o.destination):
		return o, fmt.Errorf("the input destination is %s, the root of a drive or share; give a folder in it, such as %s", o.destination, strings.TrimSuffix(o.destination, `\`)+`\Data`)
	}
	if sys := systemRoot(); dst == strings.ToLower(sys) || inside(dst, strings.ToLower(sys)) {
		return o, fmt.Errorf("the input destination %s is in the Windows folder %s; this task does not copy into it", o.destination, sys)
	}
	return o, nil
}

// args are robocopy's arguments: the folders, the file patterns, then the switches. No value can start
// with / or -, so robocopy never reads one as a switch; the lists after /XF and /XD come last.
func (o options) args(checkOnly bool) []string {
	a := append([]string{o.source, o.destination}, o.files...)
	switch {
	case o.mirror:
		a = append(a, "/MIR")
	case o.recurse:
		a = append(a, "/E")
	}
	a = append(a, "/R:"+strconv.Itoa(o.retries), "/W:"+strconv.Itoa(o.wait))
	if o.threads > 0 {
		a = append(a, "/MT:"+strconv.Itoa(o.threads))
	}
	if checkOnly {
		a = append(a, "/L")
	}
	// No progress, no folder lines and no header; byte counts as numbers and the output in UTF-16, so the
	// summary can be read and names outside the console code page come through.
	a = append(a, "/NP", "/NDL", "/NJH", "/BYTES", "/UNICODE")
	if len(o.excludeFiles) > 0 {
		a = append(append(a, "/XF"), o.excludeFiles...)
	}
	if len(o.exclDir) > 0 {
		a = append(append(a, "/XD"), o.exclDir...)
	}
	return a
}

// The columns of robocopy's summary rows.
const (
	colTotal = iota
	colCopied
	colSkipped
	colMismatch
	colFailed
	colExtras
)

type counts struct{ dirs, files, bytes [6]int64 }

// summary reads the dirs, files and bytes rows of robocopy's job summary. The row labels are translated
// on non-English Windows, so the rows are found by place: the first three lines after the last dashed
// line that end in six numbers after a colon.
func summary(out string) (counts, bool) {
	var c counts
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	start := -1
	for i, l := range lines {
		if t := strings.TrimSpace(l); len(t) >= 20 && strings.Trim(t, "-") == "" {
			start = i
		}
	}
	if start < 0 {
		return c, false
	}
	var rows [][6]int64
	for _, l := range lines[start+1:] {
		_, rest, ok := strings.Cut(l, ":")
		f := strings.Fields(rest)
		if !ok || len(f) != 6 {
			continue
		}
		var row [6]int64
		good := true
		for i, s := range f {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil || n < 0 {
				good = false
				break
			}
			row[i] = n
		}
		if good {
			rows = append(rows, row)
		}
		if len(rows) == 3 {
			c.dirs, c.files, c.bytes = rows[0], rows[1], rows[2]
			return c, true
		}
	}
	return counts{}, false
}

func intIn(name string, def, lo, hi int) (int, error) {
	n, err := task.Int(name, def)
	if err != nil {
		return 0, err
	}
	if n < lo || n > hi {
		return 0, fmt.Errorf("the input %s is %d; give a number from %d to %d", name, n, lo, hi)
	}
	return n, nil
}

func folder(name string) (string, error) {
	v, err := task.Required(name)
	if err != nil {
		return "", err
	}
	return winPath(name, v)
}

// patterns reads a list of file names or wildcard patterns.
func patterns(name string) ([]string, error) {
	l := task.List(name)
	for _, p := range l {
		if err := pattern(name, p); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// pattern accepts one file or folder name, with * and ? as wildcards.
func pattern(input, p string) error {
	bad := func(why string) error { return fmt.Errorf("the input %s holds %q; %s", input, p, why) }
	if err := check.Line(input, p); err != nil {
		return err
	}
	switch {
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-"):
		return bad("a name cannot start with / or -, which robocopy reads as an option")
	case strings.ContainsAny(p, `\/:"<>|`):
		return bad(`give a name or a pattern such as *.log, without \ / : " < > or |`)
	case strings.Trim(p, ". ") == "":
		return bad("a name cannot be only dots and spaces")
	case len(p) > 255:
		return bad("it is longer than 255 characters")
	}
	return nil
}

// winPath checks p, the value of input, as a full Windows path, on any OS: a drive path such as C:\Data
// or a share path such as \\server\share\Data. It refuses \\?\ and \\.\ device paths, . and .. segments,
// reserved characters, device names such as CON, and names ending in a dot or a space, which Windows
// drops, so C:\Data. could not pass as another folder than C:\Data. It returns p with \ separators and
// no trailing separator, except for a root such as C:\.
func winPath(input, p string) (string, error) {
	bad := func(why string) error { return fmt.Errorf("the input %s is %q; %s", input, p, why) }
	if err := check.Line(input, p); err != nil {
		return "", err
	}
	s := strings.ReplaceAll(p, "/", `\`)
	var vol, rest string
	switch {
	case strings.HasPrefix(s, `\\?\`) || strings.HasPrefix(s, `\\.\`):
		return "", bad(`device paths starting \\?\ or \\.\ are refused`)
	case len(s) >= 3 && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z' && s[1] == ':' && s[2] == '\\':
		vol, rest = strings.ToUpper(s[:1])+":", s[3:]
	case strings.HasPrefix(s, `\\`):
		parts := strings.SplitN(s[2:], `\`, 3)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", bad(`a share path needs a server and a share, such as \\server\share\Data`)
		}
		for _, n := range parts[:2] {
			if strings.ContainsAny(n, `<>:"|?*`) || strings.Trim(n, ". ") == "" {
				return "", bad("the server or share name is not valid")
			}
		}
		vol = `\\` + parts[0] + `\` + parts[1]
		if len(parts) == 3 {
			rest = parts[2]
		}
	default:
		return "", bad(`give a full path, such as C:\Data or \\server\share\Data`)
	}
	var segs []string
	for _, seg := range strings.Split(rest, `\`) {
		switch {
		case seg == "":
			continue
		case seg == "." || seg == "..":
			return "", bad("it cannot hold . or .. segments")
		case len(seg) > 255:
			return "", bad("a name in it is longer than 255 characters")
		case strings.ContainsAny(seg, `<>:"|?*`):
			return "", bad(`a name in it holds one of < > : " | ? *`)
		case strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " "):
			return "", bad("a name in it ends in a dot or a space, which Windows drops")
		case device(seg):
			return "", bad(fmt.Sprintf("%s is a device name, such as CON or NUL", seg))
		}
		segs = append(segs, seg)
	}
	if len(segs) == 0 {
		return vol + `\`, nil
	}
	return vol + `\` + strings.Join(segs, `\`), nil
}

// device reports a name Windows opens as a device in any folder, also with an extension.
func device(seg string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(seg), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && '0' <= base[3] && base[3] <= '9'
}

// root reports whether p, as winPath returns it, is a drive root or a share root.
func root(p string) bool {
	return strings.HasSuffix(p, `\`) || strings.Count(p, `\`) == 3 && strings.HasPrefix(p, `\\`)
}

// inside reports whether p is in the folder dir; both are lower case, as winPath returns them.
func inside(p, dir string) bool {
	if !strings.HasSuffix(dir, `\`) {
		dir += `\`
	}
	return strings.HasPrefix(p, dir)
}

// systemRoot is the Windows folder, C:\Windows when %SystemRoot% is unset or not a full path.
func systemRoot() string {
	if p, err := winPath("SystemRoot", os.Getenv("SystemRoot")); err == nil && !root(p) {
		return p
	}
	return `C:\Windows`
}

// decode reads robocopy's /UNICODE output. Through a pipe robocopy writes the UTF-16 byte order mark and then,
// on Windows 11 at least, plain single-byte text; only bytes that hold the zero high bytes of UTF-16 are
// decoded as UTF-16 little endian. Anything else is taken as it is.
func decode(b []byte) string {
	if !bytes.HasPrefix(b, []byte{0xff, 0xfe}) {
		return string(b)
	}
	b = b[2:]
	if bytes.Count(b, []byte{0}) < len(b)/4 {
		return string(b)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}
