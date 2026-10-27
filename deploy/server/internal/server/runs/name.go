// SPDX-License-Identifier: Apache-2.0

// Package runs creates and names runs.
package runs

import (
	"fmt"
	"strings"
	"time"

	"github.com/batikair/pipelines/internal/server/store"
)

// DefaultNameFormat is the build number format of a pipeline without `name`.
const DefaultNameFormat = "$(Date:yyyyMMdd)$(Rev:.r)"

// Name is a build number with every token expanded except $(Rev), whose counter the store
// keeps per RevKey.
type Name struct {
	before, after        string // the expanded text around $(Rev), or all of it in before
	revPrefix, revSuffix string // the text around the r run inside $(Rev:…)
	width                int    // the number of r; 0 when there is no $(Rev)
}

var (
	unsafe     = strings.NewReplacer(`"`, "_", "/", "_", ":", "_", "<", "_", ">", "_", `\`, "_", "|", "_", "?", "_", "*", "_", "@", "_")
	dateLayout = []struct{ token, layout string }{
		{"yyyy", "2006"}, {"MM", "01"}, {"dd", "02"}, {"HH", "15"}, {"mm", "04"}, {"ss", "05"},
	}
)

// ExpandName expands a `name` format: $(Date:…) with yyyy, MM, dd, HH, mm and ss at now in
// UTC, and $(Build.*) from vars, matched ignoring case. $(Build.BuildId), the run's id, is not
// known before the run is stored: without it in vars it becomes store.BuildIDMark, which the
// insert replaces. Any other token, or a second $(Rev), is an error. An empty format is
// DefaultNameFormat.
func ExpandName(format string, now time.Time, vars map[string]string) (Name, error) {
	if format == "" {
		format = DefaultNameFormat
	}
	var n Name
	var b strings.Builder
	for rest := format; rest != ""; {
		i := strings.Index(rest, "$(")
		if i < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:i])
		j := strings.IndexByte(rest[i:], ')')
		if j < 0 {
			return Name{}, fmt.Errorf("token '%s' is not closed", rest[i:])
		}
		token, body := rest[i:i+j+1], rest[i+2:i+j]
		rest = rest[i+j+1:]
		kind, arg, hasArg := strings.Cut(body, ":")
		switch {
		case hasArg && strings.EqualFold(kind, "Date"):
			s, err := formatDate(arg, now.UTC())
			if err != nil {
				return Name{}, fmt.Errorf("%s: %v", token, err)
			}
			b.WriteString(s)
		case hasArg && strings.EqualFold(kind, "Rev"):
			if n.width > 0 {
				return Name{}, fmt.Errorf("second $(Rev) token '%s'; a name can have only one", token)
			}
			pre, post, ok := strings.Cut(arg, "r")
			if !ok {
				return Name{}, fmt.Errorf("%s needs r for the counter", token)
			}
			suffix := strings.TrimLeft(post, "r")
			if strings.Contains(suffix, "r") {
				return Name{}, fmt.Errorf("%s may have only one run of r", token)
			}
			n = Name{before: b.String(), revPrefix: pre, revSuffix: suffix, width: 1 + len(post) - len(suffix)}
			b.Reset()
		case strings.EqualFold(body, "Build.BuildId"):
			v, ok := lookup(vars, body)
			if !ok {
				v = store.BuildIDMark
			}
			b.WriteString(v)
		default:
			v, ok := lookup(vars, body)
			if !ok || len(body) <= 6 || !strings.EqualFold(body[:6], "Build.") {
				return Name{}, fmt.Errorf("unknown token '%s'; a name allows $(Date:…), $(Rev:…) and $(Build.*)", token)
			}
			b.WriteString(v)
		}
	}
	if n.width > 0 {
		n.after = b.String()
	} else {
		n.before = b.String()
	}
	return n, nil
}

func formatDate(f string, t time.Time) (string, error) {
	if f == "" {
		return "", fmt.Errorf("date format is empty")
	}
	var b strings.Builder
next:
	for f != "" {
		for _, d := range dateLayout {
			if rest, ok := strings.CutPrefix(f, d.token); ok {
				b.WriteString(t.Format(d.layout))
				f = rest
				continue next
			}
		}
		return "", fmt.Errorf("date format allows only yyyy, MM, dd, HH, mm and ss, not '%s'", f)
	}
	return b.String(), nil
}

func lookup(vars map[string]string, name string) (string, bool) {
	for k, v := range vars {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// RevKey is the name without its $(Rev) token: runs of one pipeline with the same key share
// one counter. ok is false when the format has no $(Rev).
func (n Name) RevKey() (key string, ok bool) {
	return unsafe.Replace(n.before + n.after), n.width > 0
}

// BuildNumber is the build number with rev as the $(Rev) counter, padded with zeros to the
// number of r. Characters a file name or URL cannot carry, and a trailing dot, become _.
func (n Name) BuildNumber(rev int) string {
	s := n.before
	if n.width > 0 {
		s += n.revPrefix + fmt.Sprintf("%0*d", n.width, rev) + n.revSuffix + n.after
	}
	s = unsafe.Replace(s)
	if strings.HasSuffix(s, ".") {
		s = s[:len(s)-1] + "_"
	}
	return s
}
