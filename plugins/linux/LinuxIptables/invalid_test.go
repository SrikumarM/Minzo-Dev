// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/linux/internal/negtest"
)

// Every bad input fails before a rule changes. The fake answers -S and -C, both read-only, and records
// every other call.
func TestInvalid(t *testing.T) {
	base := map[string]string{"CHAIN": "INPUT", "PROTOCOL": "tcp", "DESTINATIONPORT": "22", "JUMP": "ACCEPT", "STATE": "present"}
	w := func(kv ...string) map[string]string { return negtest.With(base, kv...) }
	cases := []negtest.Case{
		{"chain missing", w("CHAIN", ""), "chain is required"},
		{"chain spaces", w("CHAIN", "   "), "chain is required"},
		{"chain only a newline", w("CHAIN", "\n"), "chain is required"},
		{"chain dot dot", w("CHAIN", ".."), "input chain"},
		{"chain path", w("CHAIN", "../INPUT"), "input chain"},
		{"chain root", w("CHAIN", "/"), "input chain"},
		{"chain 29 characters", w("CHAIN", strings.Repeat("C", 29)), "input chain"},
		{"chain with a space", w("CHAIN", "MY CHAIN"), "input chain"},
		{"table unknown", w("TABLE", "filters"), "input table"},
		{"state unknown", w("STATE", "installed"), "input state"},
		{"action unknown", w("ACTION", "prepend"), "input action"},
		{"ipVersion unknown", w("IPVERSION", "4"), "input ipVersion"},
		{"fragment unknown", w("FRAGMENT", "true"), "input fragment"},
		{"syn unknown", w("SYN", "yes"), "input syn"},
		{"policy unknown", negtest.With(base, "POLICY", "REJECT", "PROTOCOL", "", "DESTINATIONPORT", "", "JUMP", ""), "input policy"},
		{"flush yes", w("FLUSH", "yes"), "input flush"},
		{"chainManagement 1", w("CHAINMANAGEMENT", "1"), "input chainManagement"},
		{"numeric yes", w("NUMERIC", "yes"), "input numeric"},
		{"wait a word", w("WAIT", "abc"), "input wait"},
		{"wait negative", w("WAIT", "-1"), "input wait"},
		{"wait too long", w("WAIT", "3601"), "input wait"},
		{"wait huge", w("WAIT", strings.Repeat("9", 25)), "input wait"},
		{"ruleNum a word", w("ACTION", "insert", "RULENUM", "abc"), "input ruleNum"},
		{"ruleNum 0", w("ACTION", "insert", "RULENUM", "0"), "input ruleNum"},
		{"ruleNum negative", w("ACTION", "insert", "RULENUM", "-1"), "input ruleNum"},
		{"ruleNum huge", w("ACTION", "insert", "RULENUM", strings.Repeat("9", 25)), "input ruleNum"},
		{"ruleNum with append", w("RULENUM", "2"), "ruleNum only works with action insert"},
		{"limitBurst a word", w("LIMIT", "3/second", "LIMITBURST", "abc"), "input limitBurst"},
		{"limitBurst 0", w("LIMITBURST", "0"), "input limitBurst"},
		{"protocol 256", w("PROTOCOL", "256"), "input protocol"},
		{"protocol bare !", w("PROTOCOL", "!"), "input protocol"},
		{"protocol ! then option", w("PROTOCOL", "! -x"), "input protocol"},
		{"protocol double !", w("PROTOCOL", "!!tcp"), "input protocol"},
		{"source prefix 129", w("SOURCE", "10.0.0.0/129"), "input source"},
		{"source empty prefix", w("SOURCE", "10.0.0.0/"), "input source"},
		{"source only a prefix", w("SOURCE", "/8"), "input source"},
		{"source host with prefix", w("SOURCE", "host/8"), "input source"},
		{"source empty item", w("SOURCE", "10.0.0.1,,10.0.0.2"), "input source"},
		{"source plus prefix", w("SOURCE", "10.0.0.0/+8"), "input source"},
		{"destination port 65536", w("DESTINATIONPORT", "65536"), "input destinationPort"},
		{"destination port open range", w("DESTINATIONPORT", "80:"), "input destinationPort"},
		{"interface 16 characters", w("ININTERFACE", strings.Repeat("e", 16)), "input inInterface"},
		{"tcp flags one list", w("TCPFLAGS", "SYN,ACK"), "input tcpFlags"},
		{"tcp flags unknown", w("TCPFLAGS", "SYN,XMAS SYN"), "input tcpFlags"},
		{"counters one number", w("SETCOUNTERS", "10"), "input setCounters"},
		{"counters negative", w("SETCOUNTERS", "-1 0"), "input setCounters"},
		{"to ports 70000", w("JUMP", "REDIRECT", "TOPORTS", "70000"), "input toPorts"},
		{"dscp 64", w("JUMP", "DSCP", "SETDSCPMARK", "64"), "input setDscpMark"},
		{"dscp 0x40", w("JUMP", "DSCP", "SETDSCPMARK", "0x40"), "input setDscpMark"},
		{"dscp binary", w("JUMP", "DSCP", "SETDSCPMARK", "0b1"), "input setDscpMark"},
		{"dscp class unknown", w("JUMP", "DSCP", "SETDSCPMARKCLASS", "AF51"), "input setDscpMarkClass"},
		{"log level unknown", w("JUMP", "LOG", "LOGLEVEL", "verbose"), "input logLevel"},
		{"log prefix too long", w("JUMP", "LOG", "LOGPREFIX", strings.Repeat("p", 30)), "input logPrefix"},
		{"log prefix tab", w("JUMP", "LOG", "LOGPREFIX", "a\tb"), "input logPrefix"},
		{"comment too long", w("COMMENT", strings.Repeat("c", 257)), "input comment"},
		{"comment bad UTF-8", w("COMMENT", "a\xffb"), "input comment"},
		{"ctstate unknown", w("CTSTATE", "NEW,OPEN"), "input ctstate"},
		{"range without a dash", w("SRCRANGE", "192.0.2.1"), "input srcRange"},
		{"range of names", w("DSTRANGE", "a-b"), "input dstRange"},
		{"set flags unknown", w("MATCHSET", "mz", "MATCHSETFLAGS", "both"), "input matchSetFlags"},
		{"limit per week", w("LIMIT", "3/week"), "input limit"},
		{"owner with a space", w("UIDOWNER", "a b"), "input uidOwner"},
		{"gateway a name", w("JUMP", "TEE", "GATEWAY", "router"), "input gateway"},
		{"gateway with a zone", w("JUMP", "TEE", "GATEWAY", "fe80::1%eth0"), "input gateway"},
		{"reject answer odd", w("JUMP", "REJECT", "REJECTWITH", "tcp reset"), "input rejectWith"},
		{"icmp type odd", w("PROTOCOL", "icmp", "ICMPTYPE", "8/0/0"), "input icmpType"},
		{"match a path", w("MATCH", "../x"), "input match"},
		{"to destination with a space", w("JUMP", "DNAT", "TODESTINATION", "1.2.3.4 5"), "input toDestination"},

		{"flush and policy", map[string]string{"CHAIN": "INPUT", "FLUSH": "true", "POLICY": "DROP"}, "flush and policy"},
		{"flush with a rule input", w("FLUSH", "true"), "input protocol is a rule input"},
		{"policy with a rule input", map[string]string{"CHAIN": "INPUT", "POLICY": "DROP", "SYN": "match"}, "input syn is a rule input"},
		{"flush with chainManagement", map[string]string{"CHAIN": "INPUT", "FLUSH": "true", "CHAINMANAGEMENT": "true"}, "chainManagement cannot"},
		{"policy without a chain", map[string]string{"POLICY": "DROP"}, "chain is required"},
		{"jump and goto", w("GOTO", "MZ"), "not both"},
		{"TEE without gateway", w("JUMP", "TEE"), "gateway is needed"},
		{"gateway without TEE", w("GATEWAY", "192.0.2.7"), "gateway is needed"},
		{"reject with ACCEPT", w("REJECTWITH", "tcp-reset"), "rejectWith only works with jump REJECT"},
		{"reject with goto", negtest.With(base, "JUMP", "", "GOTO", "MZ", "REJECTWITH", "tcp-reset"), "rejectWith cannot be used with goto"},
		{"dscp value and class", w("JUMP", "DSCP", "SETDSCPMARK", "46", "SETDSCPMARKCLASS", "EF"), "not both"},
		{"set without flags", w("MATCHSET", "mz"), "go together"},
		{"flags without set", w("MATCHSETFLAGS", "src"), "go together"},
		{"16 multiport ports", w("DESTINATIONPORTS", "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16"), "more than the 15"},
	}
	// Every one-line input refuses the shell, quote, line break and option markers.
	for _, in := range []string{"CHAIN", "PROTOCOL", "SOURCE", "DESTINATION", "TCPFLAGS", "JUMP", "GATEWAY", "LOGLEVEL", "GOTO",
		"ININTERFACE", "OUTINTERFACE", "SETCOUNTERS", "SOURCEPORT", "DESTINATIONPORT", "TOPORTS", "TODESTINATION", "TOSOURCE",
		"SETDSCPMARK", "SETDSCPMARKCLASS", "SRCRANGE", "DSTRANGE", "MATCHSET", "MATCHSETFLAGS", "LIMIT", "UIDOWNER", "GIDOWNER",
		"REJECTWITH", "ICMPTYPE", "LIMITBURST", "RULENUM", "WAIT"} {
		cases = append(cases, negtest.Inject(in, w("ACTION", "insert"), "input "+name(in))...)
	}
	// List inputs split on commas and line breaks; every item is checked.
	for _, in := range []string{"MATCH", "DESTINATIONPORTS", "CTSTATE"} {
		cases = append(cases, negtest.Inject(in, base, "input "+name(in))...)
	}
	// Free text may hold shell characters, which never reach a shell, but no line break or leading -.
	for _, in := range []string{"COMMENT", "LOGPREFIX"} {
		for _, v := range []string{"x\necho INJECTED", "-x", "--x", "x\ry"} {
			cases = append(cases, negtest.Case{Name: in + " " + v, In: w(in, v), Want: "input " + name(in)})
		}
	}
	negtest.Run(t, cases, func(t *testing.T, dir string) (string, negtest.Try) {
		f := newFake()
		return dir, func(checkOnly bool) (bool, []string, error) {
			r := &task.Run{CheckOnly: checkOnly}
			err := run(r, sys{has: f.has, run: f.run, isRoot: true})
			return r.Changed, f.calls, err
		}
	})
}

// name turns an environment name back into the input name the errors use.
func name(env string) string {
	for _, n := range []string{"chain", "protocol", "source", "destination", "tcpFlags", "jump", "gateway", "logLevel", "goto",
		"inInterface", "outInterface", "setCounters", "sourcePort", "destinationPort", "destinationPorts", "toPorts", "toDestination",
		"toSource", "setDscpMark", "setDscpMarkClass", "srcRange", "dstRange", "matchSet", "matchSetFlags", "limit", "uidOwner",
		"gidOwner", "rejectWith", "icmpType", "limitBurst", "ruleNum", "wait", "match", "ctstate", "comment", "logPrefix"} {
		if task.EnvName(n) == env {
			return n
		}
	}
	return env
}
