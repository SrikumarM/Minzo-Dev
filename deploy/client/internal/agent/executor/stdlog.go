// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// The helpers of the detailed job log (ADR 0026). Every one writes through stepRun.log, so the
// job's masker hides secrets before a line is spooled, and none of the lines is parsed as a
// logging command.

// oneLine keeps text on one log line: a line break would start a line the viewer reads as plain
// output or as a command of its own.
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", `\n`, "\n", `\n`, "\r", `\n`).Replace(s)
}

// section writes a section header line.
func (s *stepRun) section(text string) { s.log("##[section]" + oneLine(text)) }

// group opens a group the viewer can fold; endgroup closes it.
func (s *stepRun) group(title string) { s.log("##[group]" + oneLine(title)) }
func (s *stepRun) endgroup()          { s.log("##[endgroup]") }

// command writes the command line argv as a ##[command] line; an argument with a space or a quote
// is quoted.
func (s *stepRun) command(argv []string) {
	args := make([]string, len(argv))
	for i, a := range argv {
		// Mask before quoting: command() escapes an inner " to \", a form the masker does not hold,
		// so a secret containing a double quote would otherwise survive MaskLine and reach the log (F13).
		a = s.m.Mask(a)
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			a = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		}
		args[i] = a
	}
	s.log("##[command]" + oneLine(strings.Join(args, " ")))
}

// stat writes the line "label: value".
func (s *stepRun) stat(label, value string) { s.log(label + ": " + oneLine(value)) }

// Progress lines are for transfers of progressMin bytes or more, one per 10 percent and never
// more than progressMaxLines for one transfer.
const (
	progressMin      = 8 << 20
	progressMaxLines = 12
)

// transfer is the progress state of one upload or download attempt.
type transfer struct {
	s     *stepRun
	label string
	next  int // the next percentage to report
	lines int
}

func (s *stepRun) newTransfer(label string) *transfer { return &transfer{s: s, label: label, next: 10} }

// progress reports done of total bytes: a line each time a multiple of 10 percent is passed, and
// none for a transfer under progressMin bytes.
func (t *transfer) progress(done, total int64) {
	if total < progressMin || t.lines >= progressMaxLines {
		return
	}
	pct := int(min(done, total) * 100 / total)
	if pct < t.next {
		return
	}
	t.next = pct/10*10 + 10
	t.lines++
	t.s.stat(t.label, fmt.Sprintf("%d%% (%s of %s)", pct/10*10, humanBytes(done), humanBytes(total)))
}

// progressReader reports the bytes read through it.
type progressReader struct {
	r     io.Reader
	n     int64
	total int64
	t     *transfer
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	p.t.progress(p.n, p.total)
	return n, err
}

// humanBytes writes n as bytes, KiB, MiB or GiB with one decimal.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, suffix := float64(n), "KMGT"
	i := -1
	for ; v >= unit && i < len(suffix)-1; i++ {
		v /= unit
	}
	return fmt.Sprintf("%.1f %ciB", v, suffix[i])
}

// sizeText is n as exact bytes, with the human form past 1 KiB.
func sizeText(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%d bytes (%s)", n, humanBytes(n))
}

// durationText is d rounded to a tenth of a second, or to the millisecond under one second.
func durationText(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

// rateText is the average rate of n bytes in d.
func rateText(n int64, d time.Duration) string {
	if d <= 0 {
		return "n/a"
	}
	return humanBytes(int64(float64(n)/d.Seconds())) + "/s"
}
