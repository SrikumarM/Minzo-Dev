// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails at once with its own error. Waiting changes nothing, so the timeout of 0 is
// there only so that a wrongly accepted input ends with "timed out", which no case wants.
func TestInvalid(t *testing.T) {
	port := map[string]string{"PORT": "1", "TIMEOUT": "0"}
	p := func(kv ...string) map[string]string { return negtest.With(port, kv...) }
	file := map[string]string{"PATH": "{dir}/f", "TIMEOUT": "0"}
	f := func(kv ...string) map[string]string { return negtest.With(file, kv...) }
	cases := []negtest.Case{
		{"neither port nor path", p("PORT", ""), "either the input port or the input path"},
		{"port and path", p("PATH", "{dir}/f"), "either the input port or the input path"},
		{"port 0", p("PORT", "0"), "between 1 and 65535"},
		{"timeout too big", p("TIMEOUT", "10000000000"), "more than 2147483647"},
		{"delay too big", p("DELAY", "10000000000"), "more than 2147483647"},
		{"port 65536", p("PORT", "65536"), "between 1 and 65535"},
		{"port -1", p("PORT", "-1"), "between 1 and 65535"},
		{"port 80-", p("PORT", "80-"), "input port"},
		{"port a word", p("PORT", "http"), "input port"},
		{"port a fraction", p("PORT", "1.5"), "input port"},
		{"port 25 digits", p("PORT", strings.Repeat("9", 25)), "input port"},
		{"portState unknown", p("PORTSTATE", "up"), "input portState"},
		{"pathState unknown", f("PATHSTATE", "gone"), "input pathState"},
		{"search with a port", p("SEARCH", "x"), "needs the input path"},
		{"search with path absent", f("PATHSTATE", "absent", "SEARCH", "x"), "needs path state present"},
		{"search invalid", f("SEARCH", "("), "input search"},
		{"search open class", f("SEARCH", "[a-"), "input search"},
		{"timeout negative", p("TIMEOUT", "-1"), "input timeout"},
		{"timeout a word", p("TIMEOUT", "abc"), "input timeout"},
		{"timeout a fraction", p("TIMEOUT", "1.5"), "input timeout"},
		{"timeout 25 digits", p("TIMEOUT", strings.Repeat("9", 25)), "input timeout"},
		{"delay negative", p("DELAY", "-1"), "input delay"},
		{"sleep 0", p("SLEEP", "0"), "input sleep"},
		{"sleep a word", p("SLEEP", "x"), "input sleep"},
		{"host with a space", p("HOST", "my host"), "input host"},
		{"host with a port", p("HOST", "localhost:80"), "input host"},
		{"host in brackets", p("HOST", "[::1]"), "input host"},
		{"host a URL", p("HOST", "http://localhost"), "input host"},
		{"path relative", f("PATH", "f"), "absolute path"},
		{"path the working folder, relative", f("PATH", "."), "absolute path"},
		{"path dot dot", f("PATH", ".."), "absolute path"},
		{"path with a dot dot part", f("PATH", "{wd}/../../f"), "without .. parts"},
		{"connectTimeout 0", p("CONNECTTIMEOUT", "0"), "input connectTimeout"},
		{"connectTimeout a word", p("CONNECTTIMEOUT", "abc"), "input connectTimeout"},
		{"connectTimeout 25 digits", p("CONNECTTIMEOUT", strings.Repeat("9", 25)), "input connectTimeout"},
		{"excludeHosts without drained", p("EXCLUDEHOSTS", "10.0.0.1"), "need port state drained"},
		{"activeConnectionStates without drained", p("ACTIVECONNECTIONSTATES", "LISTEN"), "need port state drained"},
		{"excludeHosts with a space", p("PORTSTATE", "drained", "EXCLUDEHOSTS", "my host"), "input excludeHosts"},
		{"excludeHosts a URL", p("PORTSTATE", "drained", "EXCLUDEHOSTS", "10.0.0.1,http://x"), "input excludeHosts"},
		{"activeConnectionStates unknown", p("PORTSTATE", "drained", "ACTIVECONNECTIONSTATES", "OPEN"), "input activeConnectionStates"},
		{"activeConnectionStates injection", p("PORTSTATE", "drained", "ACTIVECONNECTIONSTATES", "LISTEN;echo INJECTED"), "input activeConnectionStates"},
	}
	for _, x := range negtest.Injections {
		cases = append(cases, negtest.Case{"PORT " + x[0], p("PORT", x[1]), "input port"})
		cases = append(cases, negtest.Case{"HOST " + x[0], p("HOST", x[1]), "input host"})
		cases = append(cases, negtest.Case{"PATH " + x[0], f("PATH", x[1]), "absolute path"})
		cases = append(cases, negtest.Case{"EXCLUDEHOSTS " + x[0], p("PORTSTATE", "drained", "EXCLUDEHOSTS", x[1]), "input excludeHosts"})
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		unit = 10 * time.Millisecond
		return dir, func(checkOnly bool) (bool, []string, error) { return false, nil, run(checkOnly) }
	})
}
