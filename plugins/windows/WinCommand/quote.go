// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"strings"
)

// quoteArgv joins argv into one Windows command line that CommandLineToArgvW, and the C runtime of
// most programs, split back into the same argv.
//
// The program, argv[0], is read by its own rule: up to the closing quote when quoted, else up to a
// blank, with no backslash escapes, so it is quoted when it holds a blank and may not hold a quote.
// Every other argument is quoted when it is empty or holds a blank or a quote. Inside the quotes, a
// run of backslashes is doubled when a quote follows it, as is the run before the closing quote,
// and a quote is written \".
func quoteArgv(argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("no program is given")
	}
	for i, a := range argv {
		if strings.ContainsAny(a, "\r\n\x00") {
			return "", fmt.Errorf("item %d holds a line break or a NUL character", i+1)
		}
	}
	prog := argv[0]
	if strings.Contains(prog, `"`) {
		return "", fmt.Errorf("the program %s holds a quote, which a Windows program name cannot", prog)
	}
	var b strings.Builder
	if strings.ContainsAny(prog, " \t") {
		b.WriteString(`"` + prog + `"`)
	} else {
		b.WriteString(prog)
	}
	for _, a := range argv[1:] {
		b.WriteByte(' ')
		b.WriteString(quoteArg(a))
	}
	return b.String(), nil
}

// quoteArg quotes one argument after the program.
func quoteArg(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\"") {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(a); i++ {
		switch c := a[i]; c {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*slashes+1) + `"`)
			slashes = 0
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
			b.WriteByte(c)
			slashes = 0
		}
	}
	b.WriteString(strings.Repeat(`\`, 2*slashes))
	b.WriteByte('"')
	return b.String()
}
