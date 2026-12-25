// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"

	"minzo.dev/plugins/internal/task"
)

// flags are the only arguments starting with - that the task may pass, so no input becomes an option.
var flags = strings.Fields(`-w -t -S -C -A -I -D -N -X -F -P -p --sport --dport --tcp-flags --syn --icmp-type --icmpv6-type
	-s -d -i -o -f -m --dports --ctstate --state --src-range --dst-range --match-set --limit --limit-burst --uid-owner
	--gid-owner --comment -c -j -g --log-prefix --log-level --to-destination --to-source --to-ports --set-dscp
	--set-dscp-class --gateway --reject-with`)

// FuzzInputs drives the input reader and the rule builder: no panic, an error changes nothing, checkOnly
// changes nothing, and every argument the tools get is a known flag or a value without a control character.
func FuzzInputs(f *testing.F) {
	f.Add("INPUT", "tcp", "10.0.0.0/8", "22", "ACCEPT", "present", "append", "ipv4", "", "", "comment", "ssh", "false")
	f.Add("INPUT", "! udp", "!host.example", "1024:65535", "", "absent", "insert", "both", "conntrack", "NEW,ESTABLISHED", "rejectWith", "tcp-reset", "true")
	f.Add("MZ", "", "", "", "RETURN", "present", "append", "ipv6", "", "", "chainManagement", "true", "")
	f.Add("INPUT", "", "", "", "", "", "", "", "", "", "flush", "true", "")
	f.Add("FORWARD", "", "", "", "", "", "", "", "", "", "policy", "DROP", "")
	f.Add("-x", "$(echo INJECTED)", "x;echo INJECTED", "`echo INJECTED`", "x|y", "installed", "prepend", "4", "a\nb", "OPEN", "wait", "-1", "yes")
	f.Add("..", "256", "10.0.0.0/129", "65536", "TEE", "present", "insert", "ipv4", "--x", "x'y", "ruleNum", "0", "TRUE")
	f.Add("INPUT", "icmp", "", "", "LOG", "present", "append", "both", "", "", "logPrefix", "-x", "false")
	f.Add("INPUT", "tcp", "", "", "DSCP", "", "", "", "", "", "setDscpMark", "0x40", "")
	f.Add("INPUT", "tcp", "", "", "", "", "", "", "multiport", "", "destinationPorts", "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16", "")
	f.Fuzz(func(t *testing.T, chain, proto, src, dport, jump, state, action, ver, match, ctstate, extraName, extraValue, checkOnly string) {
		task.Out = io.Discard
		in := map[string]string{"CHAIN": chain, "PROTOCOL": proto, "SOURCE": src, "DESTINATIONPORT": dport, "JUMP": jump,
			"STATE": state, "ACTION": action, "IPVERSION": ver, "MATCH": match, "CTSTATE": ctstate, "CHECKONLY": checkOnly}
		if extraName != "" {
			in[task.EnvName(extraName)] = extraValue
		}
		for k, v := range in {
			if err := os.Setenv("INPUT_"+k, v); err != nil {
				return // the environment cannot hold a NUL byte, so the agent never passes one
			}
		}
		defer func() {
			for k := range in {
				os.Unsetenv("INPUT_" + k)
			}
		}()
		co, _, err := task.Bool("checkOnly")
		if err != nil {
			return // task.Main fails before run
		}
		fk := newFake("iptables|filter|INPUT|-p tcp --dport 22 -j ACCEPT", "iptables|filter|MZ")
		var argvs [][]string
		spy := func(name string, args ...string) (string, int, error) {
			argvs = append(argvs, args)
			return fk.run(name, args...)
		}
		r := &task.Run{CheckOnly: co}
		err = run(r, sys{has: fk.has, run: spy, isRoot: true})
		// The fake's changes fail only for a missing chain, so every other error comes before the first change.
		if err != nil && len(fk.calls) != 0 && !strings.Contains(err.Error(), "No chain") {
			t.Fatalf("calls %q after error %v", fk.calls, err)
		}
		if co && len(fk.calls) != 0 {
			t.Fatalf("checkOnly made calls %q", fk.calls)
		}
		for _, a := range argvs {
			for i, v := range a {
				if v == "" || strings.ContainsFunc(v, unicode.IsControl) {
					t.Fatalf("argument %d of %q is empty or holds a control character", i, a)
				}
				// The value after -t is the table, after a command the chain; neither can start with -.
				if strings.HasPrefix(v, "-") && !slices.Contains(flags, v) {
					t.Fatalf("argument %q of %q is not a known flag", v, a)
				}
			}
		}
	})
}
