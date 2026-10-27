// SPDX-License-Identifier: Apache-2.0

// Package diag holds the positioned diagnostics every compile stage reports.
package diag

import (
	"fmt"
)

// MaxReported is the number of diagnostics after which reporting stops.
const MaxReported = 100

// Severity says whether a diagnostic fails the compile.
type Severity uint8

const (
	Error Severity = iota
	Warning
)

func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}
	return "error"
}

// MarshalText writes the severity as "error" or "warning".
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Pos is a place in a pipeline file. File is the path, or path@alias for a file from a
// repository resource. Line and Col are 1-based; Col counts characters, not bytes.
type Pos struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

func (p Pos) String() string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col) }

// Diagnostic is one positioned compile message.
type Diagnostic struct {
	Severity Severity `json:"severity"`
	Pos
	Message string `json:"message"`
}

func (d Diagnostic) String() string {
	if d.Severity == Warning {
		return fmt.Sprintf("%s: warning: %s", d.Pos, d.Message)
	}
	return fmt.Sprintf("%s: %s", d.Pos, d.Message)
}

// List collects diagnostics in the order found. It reports each distinct diagnostic once and
// stops at MaxReported.
type List struct {
	items  []Diagnostic
	seen   map[Diagnostic]bool
	full   bool
	errors bool // also counts errors dropped by the cap
}

// Add records d unless an identical diagnostic is already recorded or the list is full.
func (l *List) Add(d Diagnostic) {
	if l.seen[d] {
		return
	}
	if d.Severity == Error {
		l.errors = true
	}
	if len(l.items) >= MaxReported {
		l.full = true
		return
	}
	if l.seen == nil {
		l.seen = map[Diagnostic]bool{}
	}
	l.seen[d] = true
	l.items = append(l.items, d)
}

// Errorf records an error at p.
func (l *List) Errorf(p Pos, format string, args ...any) {
	l.Add(Diagnostic{Severity: Error, Pos: p, Message: fmt.Sprintf(format, args...)})
}

// Warnf records a warning at p.
func (l *List) Warnf(p Pos, format string, args ...any) {
	l.Add(Diagnostic{Severity: Warning, Pos: p, Message: fmt.Sprintf(format, args...)})
}

// Items returns the recorded diagnostics.
func (l *List) Items() []Diagnostic { return l.items }

// HasErrors reports whether any error was added, including one dropped by the cap.
func (l *List) HasErrors() bool { return l.errors }

// Full reports whether diagnostics were dropped because the list reached MaxReported.
func (l *List) Full() bool { return l.full }
