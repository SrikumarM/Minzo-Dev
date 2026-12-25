// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// chain is one chain of the fake: a policy for a built-in chain, and its rules as show writes them.
type chain struct {
	policy string
	rules  []string
}

// fake is a machine with iptables and ip6tables kept in memory, keyed "tool|table|chain". It answers
// -S and -C, applies every other command and records it in calls. refuse makes -C exit 2 for a tool.
type fake struct {
	tools  string
	chains map[string]chain
	refuse string
	calls  []string
}

func newFake(rules ...string) *fake {
	f := &fake{tools: "iptables ip6tables", chains: map[string]chain{}}
	for _, t := range []string{"iptables", "ip6tables"} {
		for _, c := range []string{"INPUT", "FORWARD", "OUTPUT"} {
			f.chains[t+"|filter|"+c] = chain{policy: "ACCEPT"}
		}
		for _, c := range []string{"PREROUTING", "INPUT", "OUTPUT", "POSTROUTING"} {
			f.chains[t+"|nat|"+c] = chain{policy: "ACCEPT"}
		}
	}
	for _, r := range rules {
		p := strings.SplitN(r, "|", 4)
		k := strings.Join(p[:3], "|")
		c := f.chains[k]
		if len(p) == 4 {
			c.rules = append(c.rules, p[3])
		}
		f.chains[k] = c
	}
	return f
}

func (f *fake) has(n string) bool { return strings.Contains(" "+f.tools+" ", " "+n+" ") }

func (f *fake) run(name string, args ...string) (string, int, error) {
	a := args
	if a[0] == "-w" {
		a = a[2:]
	}
	if a[0] != "-t" {
		return "", 2, errors.New("no table")
	}
	table, op, a := a[1], a[2], a[3:]
	ch := ""
	if len(a) > 0 {
		ch, a = a[0], a[1:]
	}
	key := name + "|" + table + "|" + ch
	c, ok := f.chains[key]
	no := errors.New("exit 1: No chain/target/match by that name")
	switch op {
	case "-S":
		var b strings.Builder
		for _, k := range slices.Sorted(func(yield func(string) bool) {
			for k := range f.chains {
				if (ch == "" && strings.HasPrefix(k, name+"|"+table+"|")) || k == key {
					yield(k)
				}
			}
		}) {
			n, c := k[strings.LastIndex(k, "|")+1:], f.chains[k]
			if c.policy != "" {
				b.WriteString("-P " + n + " " + c.policy + "\n")
			} else {
				b.WriteString("-N " + n + "\n")
			}
			for _, r := range c.rules {
				b.WriteString("-A " + n + " " + r + "\n")
			}
		}
		if b.Len() == 0 {
			return "", 1, no
		}
		return b.String(), 0, nil
	case "-C":
		if name == f.refuse {
			return "", 2, errors.New("exit 2: Bad argument")
		}
		if ok && slices.Contains(c.rules, show(a)) {
			return "", 0, nil
		}
		return "", 1, no
	}
	f.calls = append(f.calls, name+" "+show(args))
	switch op {
	case "-A", "-I":
		if !ok {
			return "", 1, no
		}
		if i := slices.Index(a, "-c"); i >= 0 {
			a = a[:i]
		}
		if op == "-I" && len(a) > 0 && a[0] >= "0" && a[0] <= "9" {
			a = a[1:]
		}
		c.rules = append(c.rules, show(a))
	case "-D":
		i := slices.Index(c.rules, show(a))
		if i < 0 {
			return "", 1, no
		}
		c.rules = slices.Delete(c.rules, i, i+1)
	case "-N":
		c = chain{}
	case "-X":
		delete(f.chains, key)
		return "", 0, nil
	case "-F":
		for k, c := range f.chains {
			if k == key || (ch == "" && strings.HasPrefix(k, name+"|"+table+"|")) {
				c.rules = nil
				f.chains[k] = c
			}
		}
		return "", 0, nil
	case "-P":
		c.policy = a[0]
	}
	f.chains[key] = c
	return "", 0, nil
}

func setInputs(t *testing.T, in map[string]string) {
	t.Helper()
	for k, v := range in {
		t.Setenv("INPUT_"+k, v)
	}
}

func TestRun(t *testing.T) {
	task.Out = io.Discard
	ssh := map[string]string{"CHAIN": "INPUT", "PROTOCOL": "tcp", "DESTINATIONPORT": "22", "JUMP": "ACCEPT"}
	with := func(base map[string]string, kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	const sshRule = "iptables|filter|INPUT|-p tcp --dport 22 -j ACCEPT"
	tests := []struct {
		name      string
		f         *fake
		in        map[string]string
		checkOnly bool
		calls     string
	}{
		{"append", newFake(), ssh, false, "iptables -t filter -A INPUT -p tcp --dport 22 -j ACCEPT"},
		{"present already", newFake(sshRule), ssh, false, ""},
		{"checkOnly", newFake(), ssh, true, ""},
		{"insert at a number", newFake(), with(ssh, "ACTION", "insert", "RULENUM", "2", "COMMENT", "ssh in"), false,
			`iptables -t filter -I INPUT 2 -p tcp --dport 22 -m comment --comment "ssh in" -j ACCEPT`},
		{"insert first", newFake(), with(ssh, "ACTION", "insert"), false, "iptables -t filter -I INPUT -p tcp --dport 22 -j ACCEPT"},
		{"absent deletes every copy", newFake(sshRule, sshRule), with(ssh, "STATE", "absent"), false,
			"iptables -t filter -D INPUT -p tcp --dport 22 -j ACCEPT|iptables -t filter -D INPUT -p tcp --dport 22 -j ACCEPT"},
		{"absent already", newFake(), with(ssh, "STATE", "absent"), false, ""},
		{"absent checkOnly", newFake(sshRule), with(ssh, "STATE", "absent"), true, ""},
		{"both versions", newFake(), map[string]string{"CHAIN": "INPUT", "PROTOCOL": "icmp", "ICMPTYPE": "echo-request", "JUMP": "ACCEPT", "IPVERSION": "both"}, false,
			"iptables -t filter -A INPUT -p icmp --icmp-type echo-request -j ACCEPT|ip6tables -t filter -A INPUT -p icmp --icmpv6-type echo-request -j ACCEPT"},
		{"ipv6 only", newFake(), with(ssh, "IPVERSION", "ipv6"), false, "ip6tables -t filter -A INPUT -p tcp --dport 22 -j ACCEPT"},
		{"wait and table", newFake(), map[string]string{"TABLE": "nat", "CHAIN": "POSTROUTING", "OUTINTERFACE": "eth0", "JUMP": "MASQUERADE", "WAIT": "5"}, false,
			"iptables -w 5 -t nat -A POSTROUTING -o eth0 -j MASQUERADE"},
		{"counters only when adding", newFake(), with(ssh, "SETCOUNTERS", "10 2000"), false, "iptables -t filter -A INPUT -p tcp --dport 22 -j ACCEPT -c 10 2000"},
		{"counters present", newFake(sshRule), with(ssh, "SETCOUNTERS", "10 2000"), false, ""},
		{"negated source", newFake(), map[string]string{"CHAIN": "INPUT", "SOURCE": "! 10.0.0.0/8", "JUMP": "DROP"}, false, "iptables -t filter -A INPUT ! -s 10.0.0.0/8 -j DROP"},
		{"reject sets the jump", newFake(), map[string]string{"CHAIN": "INPUT", "PROTOCOL": "tcp", "REJECTWITH": "tcp-reset"}, false,
			"iptables -t filter -A INPUT -p tcp -j REJECT --reject-with tcp-reset"},
		{"ctstate with conntrack", newFake(), map[string]string{"CHAIN": "INPUT", "CTSTATE": "established, related", "JUMP": "ACCEPT"}, false,
			"iptables -t filter -A INPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT"},
		{"ctstate with state", newFake(), map[string]string{"CHAIN": "INPUT", "MATCH": "state", "CTSTATE": "NEW", "JUMP": "ACCEPT"}, false,
			"iptables -t filter -A INPUT -m state --state NEW -j ACCEPT"},
		{"multiport listed once", newFake(), map[string]string{"CHAIN": "INPUT", "PROTOCOL": "tcp", "MATCH": "multiport", "DESTINATIONPORTS": "80\n443\n8000:8100", "JUMP": "ACCEPT"}, false,
			"iptables -t filter -A INPUT -p tcp -m multiport --dports 80,443,8000:8100 -j ACCEPT"},
		{"empty rule", newFake(), map[string]string{"CHAIN": "FORWARD"}, false, "iptables -t filter -A FORWARD"},

		{"flush chain", newFake(sshRule), map[string]string{"CHAIN": "INPUT", "FLUSH": "true"}, false, "iptables -t filter -F INPUT"},
		{"flush empty chain", newFake(), map[string]string{"CHAIN": "INPUT", "FLUSH": "true"}, false, ""},
		{"flush table", newFake("iptables|filter|OUTPUT|-j ACCEPT"), map[string]string{"FLUSH": "true"}, false, "iptables -t filter -F"},
		{"flush checkOnly", newFake(sshRule), map[string]string{"CHAIN": "INPUT", "FLUSH": "true"}, true, ""},
		{"policy", newFake(), map[string]string{"CHAIN": "INPUT", "POLICY": "drop"}, false, "iptables -t filter -P INPUT DROP"},
		{"policy already", newFake(), map[string]string{"CHAIN": "INPUT", "POLICY": "ACCEPT"}, false, ""},
		{"policy both", newFake(), map[string]string{"CHAIN": "FORWARD", "POLICY": "DROP", "IPVERSION": "both"}, false,
			"iptables -t filter -P FORWARD DROP|ip6tables -t filter -P FORWARD DROP"},

		{"create chain", newFake(), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true"}, false, "iptables -t filter -N MZ"},
		{"create chain and rule", newFake(), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "JUMP": "RETURN"}, false,
			"iptables -t filter -N MZ|iptables -t filter -A MZ -j RETURN"},
		{"create chain checkOnly", newFake(), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "JUMP": "RETURN"}, true, ""},
		{"chain exists", newFake("iptables|filter|MZ"), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true"}, false, ""},
		{"delete chain", newFake("iptables|filter|MZ"), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "STATE": "absent"}, false, "iptables -t filter -X MZ"},
		{"delete chain gone", newFake(), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "STATE": "absent"}, false, ""},
		{"rule absent in a missing chain", newFake(), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "STATE": "absent", "JUMP": "RETURN"}, false, ""},
		{"rule absent keeps the chain", newFake("iptables|filter|MZ|-j RETURN"), map[string]string{"CHAIN": "MZ", "CHAINMANAGEMENT": "true", "STATE": "absent", "JUMP": "RETURN"}, false,
			"iptables -t filter -D MZ -j RETURN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			s := sys{has: tt.f.has, run: tt.f.run, isRoot: true}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, s); err != nil {
				t.Fatal(err)
			}
			want := tt.calls != "" || tt.checkOnly
			if got := strings.Join(tt.f.calls, "|"); got != tt.calls || r.Changed != want {
				t.Fatalf("calls %q changed %v, want %q %v", got, r.Changed, tt.calls, want)
			}
			if tt.checkOnly {
				return
			}
			// A second run finds everything in place.
			tt.f.calls = nil
			r = &task.Run{}
			if err := run(r, s); err != nil || r.Changed || len(tt.f.calls) != 0 {
				t.Errorf("second run: err %v changed %v calls %q", err, r.Changed, tt.f.calls)
			}
		})
	}
}

// TestRuleArgs sets every rule input and checks where each lands, with the right -m before its options.
func TestRuleArgs(t *testing.T) {
	setInputs(t, map[string]string{
		"CHAIN": "FORWARD", "PROTOCOL": "tcp", "SOURCE": "10.0.0.0/255.0.0.0,host.example", "DESTINATION": "!192.0.2.1",
		"TCPFLAGS": "SYN,ACK,FIN,RST SYN", "MATCH": "tcp", "JUMP": "LOG", "LOGPREFIX": "mz drop: ", "LOGLEVEL": "info",
		"ININTERFACE": "eth+", "OUTINTERFACE": "! docker0", "FRAGMENT": "notFragments", "SOURCEPORT": "1024:65535",
		"DESTINATIONPORT": "! 22", "DESTINATIONPORTS": "80,443", "SYN": "match", "COMMENT": "every option",
		"CTSTATE": "NEW", "SRCRANGE": "192.0.2.1-192.0.2.9", "DSTRANGE": "! 198.51.100.1-198.51.100.2",
		"MATCHSET": "mzset", "MATCHSETFLAGS": "src,dst", "LIMIT": "3/second", "LIMITBURST": "5",
		"UIDOWNER": "! 1000-2000", "GIDOWNER": "mz", "ICMPTYPE": "8",
	})
	in, err := read()
	if err != nil {
		t.Fatal(err)
	}
	want := "-p tcp --sport 1024:65535 ! --dport 22 --tcp-flags SYN,ACK,FIN,RST SYN --syn --icmp-type 8 " +
		"-s 10.0.0.0/255.0.0.0,host.example ! -d 192.0.2.1 -i eth+ ! -o docker0 ! -f -m tcp " +
		"-m multiport --dports 80,443 -m conntrack --ctstate NEW -m iprange --src-range 192.0.2.1-192.0.2.9 " +
		"! --dst-range 198.51.100.1-198.51.100.2 -m set --match-set mzset src,dst -m limit --limit 3/second --limit-burst 5 " +
		`-m owner ! --uid-owner 1000-2000 --gid-owner mz -m comment --comment "every option" -j LOG --log-prefix "mz drop:" --log-level info`
	if got := show(in.rule); got != want {
		t.Errorf("rule\n%s\nwant\n%s", got, want)
	}
	// Target options of the other targets.
	for _, c := range []struct{ in, want string }{
		{"JUMP=DNAT TODESTINATION=[2001:db8::5]:8080", "-j DNAT --to-destination [2001:db8::5]:8080"},
		{"JUMP=SNAT TOSOURCE=192.0.2.1-192.0.2.9", "-j SNAT --to-source 192.0.2.1-192.0.2.9"},
		{"JUMP=REDIRECT TOPORTS=8080-8090", "-j REDIRECT --to-ports 8080-8090"},
		{"JUMP=DSCP SETDSCPMARK=0x2e", "-j DSCP --set-dscp 0x2e"},
		{"JUMP=DSCP SETDSCPMARKCLASS=EF", "-j DSCP --set-dscp-class EF"},
		{"JUMP=TEE GATEWAY=192.0.2.7", "-j TEE --gateway 192.0.2.7"},
		{"GOTO=MZ", "-g MZ"},
	} {
		t.Run(c.want, func(t *testing.T) {
			m := map[string]string{"CHAIN": "PREROUTING"}
			for _, kv := range strings.Fields(c.in) {
				k, v, _ := strings.Cut(kv, "=")
				m[k] = v
			}
			setInputs(t, m)
			for _, k := range []string{"PROTOCOL", "SOURCE", "DESTINATION", "TCPFLAGS", "MATCH", "LOGPREFIX", "LOGLEVEL", "ININTERFACE",
				"OUTINTERFACE", "FRAGMENT", "SOURCEPORT", "DESTINATIONPORT", "DESTINATIONPORTS", "SYN", "COMMENT", "CTSTATE", "SRCRANGE",
				"DSTRANGE", "MATCHSET", "MATCHSETFLAGS", "LIMIT", "LIMITBURST", "UIDOWNER", "GIDOWNER", "ICMPTYPE"} {
				if _, ok := m[k]; !ok {
					t.Setenv("INPUT_"+k, "")
				}
			}
			if _, ok := m["JUMP"]; !ok {
				t.Setenv("INPUT_JUMP", "")
			}
			in, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if got := show(in.rule); got != c.want {
				t.Errorf("rule %s, want %s", got, c.want)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	task.Out = io.Discard
	ssh := map[string]string{"CHAIN": "INPUT", "PROTOCOL": "tcp", "DESTINATIONPORT": "22", "JUMP": "ACCEPT"}
	tests := []struct {
		name   string
		f      *fake
		in     map[string]string
		root   bool
		check  bool
		want   string
		nCalls int
	}{
		{"no iptables", &fake{tools: "ip6tables"}, ssh, true, false, "iptables is not on PATH", 0},
		{"no ip6tables for both", &fake{tools: "iptables"}, map[string]string{"CHAIN": "INPUT", "IPVERSION": "both"}, true, false, "ip6tables is not on PATH", 0},
		{"not root", newFake(), ssh, false, false, "needs root", 0},
		{"ip6tables refuses before iptables changes", func() *fake { f := newFake(); f.refuse = "ip6tables"; return f }(),
			map[string]string{"CHAIN": "INPUT", "SOURCE": "10.0.0.1", "IPVERSION": "both"}, true, false, "Bad argument", 0},
		{"read fails without root", func() *fake { f := newFake(); f.refuse = "iptables"; return f }(), ssh, false, true, "reading the rules needs root", 0},
		{"flush a missing chain", newFake(), map[string]string{"CHAIN": "MZ", "FLUSH": "true"}, true, false, "does not exist", 0},
		{"policy of a missing chain", newFake(), map[string]string{"CHAIN": "MZ", "POLICY": "DROP"}, true, false, "does not exist", 0},
		{"policy of a user chain", newFake("iptables|filter|MZ"), map[string]string{"CHAIN": "MZ", "POLICY": "DROP"}, true, false, "not a built-in chain", 0},
		{"rule in a missing chain", newFake(), map[string]string{"CHAIN": "MZ", "JUMP": "ACCEPT"}, true, false, "No chain", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setInputs(t, tt.in)
			r := &task.Run{CheckOnly: tt.check}
			err := run(r, sys{has: tt.f.has, run: tt.f.run, isRoot: tt.root})
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(tt.f.calls) != tt.nCalls {
				t.Errorf("err %v, calls %q; want an error with %q and %d calls", err, tt.f.calls, tt.want, tt.nCalls)
			}
			// A failure before the first change (no rule call made) reports no change; not root is one of them.
			if tt.nCalls == 0 && r.Changed {
				t.Errorf("changed is true, yet nothing changed")
			}
		})
	}
}

// checkOnly works without root as far as the rules can be read.
func TestCheckOnlyWithoutRoot(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"CHAIN": "INPUT", "JUMP": "DROP"})
	f := newFake()
	r := &task.Run{CheckOnly: true}
	if err := run(r, sys{has: f.has, run: f.run}); err != nil || !r.Changed || len(f.calls) != 0 {
		t.Errorf("err %v changed %v calls %q", err, r.Changed, f.calls)
	}
}
