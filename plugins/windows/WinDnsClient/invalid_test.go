// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// TestInvalidInputs: reading the adapters is allowed; no case may reach Set.
func TestInvalidInputs(t *testing.T) {
	eth := func(k, v string) map[string]string { return map[string]string{"adapter": "Ethernet", k: v} }
	srv := func(v string) map[string]string { return eth("servers", v) }
	cases := []checktest.Case{
		{"adapter missing", map[string]string{"servers": "8.8.8.8"}, "adapter is required"},
		{"adapter empty", map[string]string{"adapter": ""}, "adapter is required"},
		{"adapter spaces", map[string]string{"adapter": "   "}, "adapter is required"},
		{"adapter newline only", map[string]string{"adapter": "\n"}, "adapter is required"},
		{"adapter with a new line", map[string]string{"adapter": "Ethernet\nWi-Fi"}, "the input adapter"},
		{"adapter with a tab", map[string]string{"adapter": "Ether\tnet"}, "the input adapter"},
		{"adapter starting with -", map[string]string{"adapter": "-InterfaceIndex"}, "the input adapter"},
		{"adapter --", map[string]string{"adapter": "--"}, "the input adapter"},
		{"adapter too long", map[string]string{"adapter": strings.Repeat("a", 257)}, "the input adapter"},
		{"adapter pattern", map[string]string{"adapter": "Eth*"}, "the input adapter"},
		{"adapter question mark", map[string]string{"adapter": "Etherne?"}, "the input adapter"},
		{"adapter brackets", map[string]string{"adapter": "[E]thernet"}, "the input adapter"},
		{"adapter two stars", map[string]string{"adapter": "**"}, "the input adapter"},
		{"adapter unknown", map[string]string{"adapter": "Ethernet 9"}, "the input adapter"},
		{"adapter path", map[string]string{"adapter": `C:\Windows`}, "the input adapter"},
		{"adapter dotdot", map[string]string{"adapter": `..\..\x`}, "the input adapter"},
		{"family unknown", eth("addressFamily", "ipv5"), "the input addressFamily"},
		{"family number", eth("addressFamily", "4"), "the input addressFamily"},
		{"family both words", eth("addressFamily", "ipv4,ipv6"), "the input addressFamily"},
		{"servers only commas", srv(", ,"), "the input servers"},
		{"servers word", srv("dns.google"), "the input servers"},
		{"servers two on one line", srv("1.1.1.1 8.8.8.8"), "the input servers"},
		{"servers with semicolon", srv("1.1.1.1;8.8.8.8"), "the input servers"},
		{"servers with a port", srv("1.1.1.1:53"), "the input servers"},
		{"servers with a prefix", srv("10.0.0.0/8"), "the input servers"},
		{"servers octet too big", srv("256.1.1.1"), "the input servers"},
		{"servers three parts", srv("10.0.1"), "the input servers"},
		{"servers leading zero", srv("010.0.0.1"), "the input servers"},
		{"servers negative", srv("-1"), "the input servers"},
		{"servers huge number", srv("99999999999999999999"), "the input servers"},
		{"servers hex word", srv("0x7f000001"), "the input servers"},
		{"servers unspecified", srv("0.0.0.0"), "the input servers"},
		{"servers broadcast", srv("255.255.255.255"), "the input servers"},
		{"servers multicast", srv("224.0.0.251"), "the input servers"},
		{"servers duplicate", srv("1.1.1.1\n8.8.8.8\n1.1.1.1"), "the input servers"},
		{"servers duplicate written another way", eth("servers", "2001:db8::1\n2001:DB8:0:0::1"), "the input servers"},
		{"servers too many", srv("1.1.1.1,1.1.1.2,1.1.1.3,1.1.1.4,1.1.1.5,1.1.1.6,1.1.1.7,1.1.1.8,1.1.1.9,1.1.1.10,1.1.1.11,1.1.1.12,1.1.1.13,1.1.1.14,1.1.1.15,1.1.1.16,1.1.1.17"), "the input servers"},
		{"ipv6 address under ipv4", srv("2001:db8::1"), "the input servers"},
		{"ipv4 address under ipv6", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "8.8.8.8"}, "the input servers"},
		{"ipv6 unspecified", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "::"}, "the input servers"},
		{"ipv6 multicast", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "ff02::fb"}, "the input servers"},
		{"ipv6 with a zone", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "fe80::1%5"}, "the input servers"},
		{"ipv6 zone payload", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "fe80::1%x;echo INJECTED"}, "the input servers"},
		{"ipv4 written as ipv6", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "::ffff:8.8.8.8"}, "the input servers"},
		{"ipv6 in brackets", map[string]string{"adapter": "Ethernet", "addressFamily": "ipv6", "servers": "[2001:db8::1]"}, "the input servers"},
		{"both with only ipv4", map[string]string{"adapter": "Ethernet", "addressFamily": "both", "servers": "8.8.8.8"}, "the input servers"},
		{"both with only ipv6", map[string]string{"adapter": "Ethernet", "addressFamily": "both", "servers": "2001:db8::1"}, "the input servers"},
		{"both bad second", map[string]string{"adapter": "Ethernet", "addressFamily": "both", "servers": "8.8.8.8\nnope"}, "the input servers"},
		{"bad servers with a bad adapter is still bad", map[string]string{"adapter": "Nope", "servers": "nope"}, "the input servers"},
		{"family off for a named adapter", map[string]string{"adapter": "OnlyV4", "addressFamily": "ipv6"}, "the input adapter"},
	}
	for i, p := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "`", `"`, "'", "x|y", "x&y") {
		cases = append(cases,
			checktest.Case{Name: "adapter payload " + string(rune('a'+i)), Inputs: map[string]string{"adapter": p}, Want: "the input adapter"},
			checktest.Case{Name: "servers payload " + string(rune('a'+i)), Inputs: srv("8.8.8.8," + p), Want: "the input servers"},
			checktest.Case{Name: "servers payload with a new line " + string(rune('a'+i)), Inputs: srv("8.8.8.8\n" + p), Want: "the input servers"},
			checktest.Case{Name: "family payload " + string(rune('a'+i)), Inputs: eth("addressFamily", "ipv4"+p), Want: "the input addressFamily"},
		)
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := &fake{adapters: machine()}
		err := run(r, f)
		return f.calls, err
	})
}

// FuzzInputs: any adapter, servers and family either succeed or fail, never panic, and never change
// anything after an error. On success every change is one Set of checked, canonical addresses.
func FuzzInputs(f *testing.F) {
	f.Add("Ethernet", "8.8.8.8\n1.1.1.1", "ipv4", false)
	f.Add("*", "1.1.1.1\n2606:4700:4700::1111", "both", true)
	f.Add("Wi-Fi", "", "ipv6", false)
	f.Add("Local Area Connection* 3", "10.1.1.1", "", false)
	for _, s := range []string{"", " ", "\n", "-x", "Eth*", "x;echo INJECTED", "$(echo INJECTED)", "`", `"'`, "x|y&z", "a\x00b",
		"1.1.1.1 8.8.8.8", "fe80::1%5", "::ffff:1.1.1.1", "0.0.0.0", "1.1.1.1,1.1.1.1", ", ,", "256.0.0.1"} {
		f.Add(s, s, "ipv4", false)
		f.Add("Ethernet", s, "both", false)
	}
	f.Fuzz(func(t *testing.T, name, servers, fam string, checkOnly bool) {
		task.Out = io.Discard
		vals := map[string]string{"INPUT_ADAPTER": name, "INPUT_SERVERS": servers, "INPUT_ADDRESSFAMILY": fam}
		for k, v := range vals {
			if strings.ContainsRune(k+v, 0) || os.Setenv(k, v) != nil {
				return // the agent cannot pass a NUL in an environment variable
			}
		}
		defer func() {
			for k := range vals {
				os.Unsetenv(k)
			}
		}()
		fk := &fake{adapters: machine()}
		r := &task.Run{CheckOnly: checkOnly}
		err := run(r, fk)
		if err != nil || checkOnly {
			if len(fk.calls) > 0 {
				t.Fatalf("err %v checkOnly %v: calls %q", err, checkOnly, fk.calls)
			}
		}
		if err != nil {
			return
		}
		for _, c := range fk.calls {
			if strings.ContainsAny(c, ";|&$`'\"\n\r\x00") {
				t.Fatalf("call %q holds a character no checked address has", c)
			}
		}
	})
}
