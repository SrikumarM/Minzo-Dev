// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: WinWaitFor changes nothing; a case that got through would only connect or stat. Every
// case has timeout 0 unless it tests the timeout, so such a case ends at once with a "timed out" error,
// which no Want matches.
func TestInvalidInputs(t *testing.T) {
	unit = time.Millisecond
	tmp := t.TempDir()
	sep := string(os.PathSeparator)
	file := tmp + sep + "ready.txt"
	cases := []checktest.Case{
		{"neither port nor path", map[string]string{}, "either the input port or the input path"},
		{"port and path", map[string]string{"port": "80", "path": file}, "either the input port or the input path"},
		{"port word", map[string]string{"port": "abc"}, "the input port"},
		{"port fraction", map[string]string{"port": "1.5"}, "the input port"},
		{"port negative", map[string]string{"port": "-1"}, "the input port"},
		{"port zero", map[string]string{"port": "0"}, "the input port"},
		{"port 65536", map[string]string{"port": "65536"}, "the input port"},
		{"port overflow", map[string]string{"port": "99999999999999999999"}, "the input port"},
		{"host with a space", map[string]string{"port": "80", "host": "a b"}, "the input host"},
		{"host with a new line", map[string]string{"port": "80", "host": "localhost\nevil"}, "the input host"},
		{"host a URL", map[string]string{"port": "80", "host": "http://localhost"}, "the input host"},
		{"host in brackets", map[string]string{"port": "80", "host": "[::1]"}, "the input host"},
		{"portState unknown", map[string]string{"port": "80", "portState": "up"}, "the input portState"},
		{"pathState unknown", map[string]string{"path": file, "pathState": "gone"}, "the input pathState"},
		{"search without path", map[string]string{"port": "80", "search": "x"}, "needs the input path"},
		{"search with absent", map[string]string{"path": file, "pathState": "absent", "search": "x"}, "needs path state present"},
		{"search invalid", map[string]string{"path": file, "search": "(a"}, "the input search"},
		{"timeout word", map[string]string{"port": "80", "timeout": "abc"}, "the input timeout"},
		{"timeout fraction", map[string]string{"port": "80", "timeout": "1.5"}, "the input timeout"},
		{"timeout negative", map[string]string{"port": "80", "timeout": "-1"}, "the input timeout"},
		{"timeout too big", map[string]string{"port": "80", "timeout": "9999999999"}, "the input timeout"},
		{"delay negative", map[string]string{"port": "80", "delay": "-1"}, "the input delay"},
		{"delay too big", map[string]string{"port": "80", "delay": "9999999999"}, "the input delay"},
		{"sleep zero", map[string]string{"port": "80", "sleep": "0"}, "the input sleep"},
		{"connectTimeout zero", map[string]string{"port": "80", "connectTimeout": "0"}, "the input connectTimeout"},
		{"connectTimeout word", map[string]string{"port": "80", "connectTimeout": "x"}, "the input connectTimeout"},
		{"connectTimeout too big", map[string]string{"port": "80", "connectTimeout": "9999999999"}, "the input connectTimeout"},
		{"excludeHosts without drained", map[string]string{"port": "80", "excludeHosts": "10.0.0.5"}, "the input excludeHosts"},
		{"excludeHosts with a path", map[string]string{"path": file, "excludeHosts": "10.0.0.5"}, "the input excludeHosts"},
		{"excludeHosts a URL", map[string]string{"port": "80", "portState": "drained", "excludeHosts": "http://x"}, "the input excludeHosts"},
		{"excludeHosts injection", map[string]string{"port": "80", "portState": "drained", "excludeHosts": "a;echo INJECTED"}, "the input excludeHosts"},
		{"path relative", map[string]string{"path": "ready.txt"}, "the input path"},
		{"path dot dot", map[string]string{"path": tmp + sep + ".." + sep + "ready.txt"}, "the input path"},
		{"path device", map[string]string{"path": tmp + sep + "CON"}, "the input path"},
		{"path reserved", map[string]string{"path": tmp + sep + "a?.txt"}, "the input path"},
		{"path with a new line", map[string]string{"path": file + "\n" + file}, "the input path"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "host " + p, Inputs: map[string]string{"port": "80", "host": p}, Want: "the input host"})
	}
	for _, c := range cases {
		if _, ok := c.Inputs["timeout"]; !ok {
			c.Inputs["timeout"] = "0"
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) { return nil, run(r.CheckOnly) })
}
