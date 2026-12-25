// SPDX-License-Identifier: Apache-2.0

// Package cmdline is what WinCommand and WinShell share: the chdir, creates, removes, stdin and
// outputEncodingOverride inputs, the command line limits, and the outputs of a run.
package cmdline

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"minzo.dev/plugins/internal/cmdrun"
	"minzo.dev/plugins/internal/task"
)

// System is what the task needs from the machine; tests give a fake.
type System interface {
	// Run checks the creates and removes gates and runs c, as cmdrun.Run does.
	Run(r *task.Run, c cmdrun.Cmd) (cmdrun.Result, error)
	// IsDir reports whether path is a folder that exists.
	IsDir(path string) (bool, error)
	// LookPath finds the file a program name runs.
	LookPath(name string) (string, error)
	// Decode turns text in Windows code page cp into UTF-8, for the code pages decode does not know.
	Decode(cp uint32, b []byte) (string, error)
}

// MaxLine is the longest command line CreateProcess takes, in UTF-16 units, without the ending NUL.
const MaxLine = 32766

// Common holds the inputs both tasks share.
type Common struct {
	Chdir                   string
	creates, removes, stdin string
	encoding                string // the outputEncodingOverride input as written
	cp                      uint32 // its code page; 0 keeps the output as the command wrote it
}

// Read reads and checks the shared inputs, without touching the machine.
func Read() (Common, error) {
	c := Common{Chdir: task.Input("chdir"), creates: task.Input("creates"), removes: task.Input("removes")}
	if c.Chdir != "" {
		if err := CheckPath("chdir", c.Chdir); err != nil {
			return c, err
		}
		if !WindowsAbs(c.Chdir) {
			return c, fmt.Errorf(`the input chdir is %q, not an absolute path such as C:\work`, c.Chdir)
		}
	}
	for _, p := range []struct{ name, value string }{{"creates", c.creates}, {"removes", c.removes}} {
		if p.value != "" {
			if err := CheckPath(p.name, p.value); err != nil {
				return c, err
			}
		}
	}
	// Not task.Input, which trims: a program that reads lines needs the last line break.
	c.stdin = os.Getenv("INPUT_STDIN")
	if strings.ContainsRune(c.stdin, 0) {
		return c, fmt.Errorf("the input stdin holds a NUL character")
	}
	if c.encoding = task.Input("outputEncodingOverride"); c.encoding != "" {
		cp, err := codePage(c.encoding)
		if err != nil {
			return c, err
		}
		c.cp = cp
	}
	return c, nil
}

// Check makes the read-only checks of the shared inputs: the folder exists, the code page is installed.
func (c Common) Check(sys System) error {
	if c.Chdir != "" {
		ok, err := sys.IsDir(c.Chdir)
		if err != nil {
			return fmt.Errorf("the input chdir: %w", err)
		}
		if !ok {
			return fmt.Errorf("the input chdir is %s, which is not a folder on this machine", c.Chdir)
		}
	}
	if c.cp != 0 {
		if _, err := decode(sys, c.cp, []byte("a")); err != nil {
			return fmt.Errorf("the input outputEncodingOverride is %q, which this machine cannot read: %v", c.encoding, err)
		}
	}
	return nil
}

// Cmd is the cmdrun command for a command line.
func (c Common) Cmd(line string) cmdrun.Cmd {
	return cmdrun.Cmd{Line: line, Dir: c.Chdir, Creates: c.creates, Removes: c.removes, Stdin: c.stdin}
}

// CheckPath refuses a path input that holds a line break, a NUL or a .. segment.
func CheckPath(name, p string) error {
	if strings.ContainsAny(p, "\r\n\x00") {
		return fmt.Errorf("the input %s holds a line break or a NUL character", name)
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
		if seg == ".." {
			return fmt.Errorf("the input %s is %q; give it without .. segments", name, p)
		}
	}
	return nil
}

// WindowsAbs reports whether p is an absolute Windows path: a drive and a separator, or a UNC path.
// It is written out, as filepath.IsAbs knows Windows paths only when built for Windows.
func WindowsAbs(p string) bool {
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		d := p[0] | 0x20
		return 'a' <= d && d <= 'z'
	}
	return len(p) > 2 && (strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//"))
}

// LineLen is the length of s in UTF-16 units, the unit of Windows' limits.
func LineLen(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// The code pages decode reads itself; the others go to system.Decode.
const (
	cpUTF16LE = 1200
	cpUTF16BE = 1201
	cpUTF8    = 65001
)

// names maps the encoding names people write to Windows code pages. Numbers, cpNNN, windows-NNNN
// and ibmNNN are read as code page numbers.
var names = map[string]uint32{
	"utf-8": cpUTF8, "utf8": cpUTF8,
	"utf-16": cpUTF16LE, "utf-16le": cpUTF16LE, "utf16": cpUTF16LE, "unicode": cpUTF16LE,
	"utf-16be": cpUTF16BE, "unicodefffe": cpUTF16BE,
	"us-ascii": 20127, "ascii": 20127,
	"latin1": 28591, "latin-1": 28591, "iso-8859-1": 28591, "iso-8859-2": 28592, "iso-8859-5": 28595,
	"iso-8859-7": 28597, "iso-8859-9": 28599, "iso-8859-15": 28605,
	"shift_jis": 932, "shift-jis": 932, "sjis": 932, "gb2312": 936, "gbk": 936, "gb18030": 54936,
	"big5": 950, "ks_c_5601-1987": 949, "euc-kr": 51949, "euc-jp": 20932,
	"koi8-r": 20866, "koi8-u": 21866,
}

// codePage reads the outputEncodingOverride input.
func codePage(name string) (uint32, error) {
	n := strings.ToLower(name)
	if cp, ok := names[n]; ok {
		return cp, nil
	}
	for _, p := range []string{"windows-", "cp", "ibm"} {
		if rest, ok := strings.CutPrefix(n, p); ok {
			n = rest
			break
		}
	}
	if v, err := strconv.ParseUint(n, 10, 16); err == nil && v > 0 {
		return uint32(v), nil
	}
	return 0, fmt.Errorf("the input outputEncodingOverride is %q, not an encoding name such as utf-8, utf-16, windows-1252 or cp437, or a code page number", name)
}

// decode turns b, in code page cp, into UTF-8. UTF-16 is read here, as Windows' own call does not take it.
func decode(sys System, cp uint32, b []byte) (string, error) {
	switch cp {
	case cpUTF8:
		return strings.ToValidUTF8(string(b), string(utf8.RuneError)), nil
	case cpUTF16LE, cpUTF16BE:
		bom := "\xff\xfe"
		if cp == cpUTF16BE {
			bom = "\xfe\xff"
		}
		s := strings.TrimPrefix(string(b), bom)
		u := make([]uint16, len(s)/2)
		for i := range u {
			lo, hi := uint16(s[2*i]), uint16(s[2*i+1])
			if cp == cpUTF16BE {
				lo, hi = hi, lo
			}
			u[i] = lo | hi<<8
		}
		out := string(utf16.Decode(u))
		if len(s)%2 == 1 { // a stream cut in the middle of a unit
			out += string(utf8.RuneError)
		}
		return out, nil
	}
	if len(b) == 0 {
		return "", nil
	}
	return sys.Decode(cp, b)
}

// SetOutputs sets rc, stdout, stderr and skipped, and the start, end and delta times when the command ran.
// With an encoding override the outputs are decoded; the log keeps the bytes as the command wrote them.
// fixErr, when not nil, cleans the decoded stderr.
func SetOutputs(r *task.Run, sys System, c Common, res cmdrun.Result, start, end time.Time, fixErr func(string) string) {
	ran := r.Changed && !r.CheckOnly && !res.Skipped
	if ran && c.cp != 0 {
		for _, s := range []*string{&res.Stdout, &res.Stderr} {
			d, err := decode(sys, c.cp, []byte(*s))
			if err != nil {
				task.Warning(fmt.Sprintf("The output could not be read as %s, so it is kept as written: %v", c.encoding, err))
				break
			}
			*s = strings.TrimRight(d, "\r\n")
		}
		task.Log("The stdout and stderr outputs are read as %s; the log lines above show the output as the command wrote it", c.encoding)
	}
	if ran && fixErr != nil {
		res.Stderr = fixErr(res.Stderr)
	}
	cmdrun.SetOutputs(res)
	task.SetOutput("skipped", strconv.FormatBool(res.Skipped))
	if ran {
		const layout = "2006-01-02 15:04:05.000000"
		task.SetOutput("start", start.Format(layout))
		task.SetOutput("end", end.Format(layout))
		task.SetOutput("delta", delta(end.Sub(start)))
	}
}

// delta writes d as H:MM:SS.ffffff.
func delta(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	h := d / time.Hour
	m := d % time.Hour / time.Minute
	s := d % time.Minute / time.Second
	us := d % time.Second / time.Microsecond
	return fmt.Sprintf("%d:%02d:%02d.%06d", h, m, s, us)
}
