// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"minzo.dev/plugins/internal/task"
)

// runner runs a program and returns its stdout and exit code. err is set when the program did not run
// or exited non-zero, so a query that answers through its exit code reads code first. Tests pass a fake.
type runner func(name string, args ...string) (out string, code int, err error)

// sys is the machine the task works on; tests pass fakes.
type sys struct {
	has    func(name string) bool
	run    runner
	isRoot bool
}

// icmpFlag is where the rule holds the ICMP type; ip6tables names the option --icmpv6-type.
const icmpFlag = "--icmp-type"

// input is the validated inputs. rule is the rule after the chain name, as iptables -C, -A and -D take it.
type input struct {
	table, chain, state, action, policy, ruleNum string
	tools                                        []string
	flush, chainMgmt                             bool
	pre, rule, counters                          []string
	ruleInputs                                   []string // the rule inputs that are set, for the conflict checks
}

// step is one change: the tool and its arguments. again, for a delete, is the check that says whether
// another copy of the rule is left to delete.
type step struct {
	what, tool  string
	args, again []string
}

func run(r *task.Run, s sys) error {
	in, err := read()
	if err != nil {
		return err
	}
	for _, t := range in.tools {
		if !s.has(t) {
			return fmt.Errorf("%s is not on PATH: install the iptables package", t)
		}
	}
	// Every tool is read before the first change, so a rule ip6tables refuses changes nothing in iptables.
	var steps []step
	for _, t := range in.tools {
		st, err := in.plan(s, t)
		if err != nil {
			return err
		}
		steps = append(steps, st...)
	}
	// Checked before r.Change, so a run without root does not report a change it never made.
	if len(steps) > 0 && !r.CheckOnly && !s.isRoot {
		return errors.New("changing iptables rules needs root: run the agent as root")
	}
	for _, st := range steps {
		if err := r.Change(st.what, func() error { return s.apply(st) }); err != nil {
			return err
		}
	}
	return nil
}

func (s sys) apply(st step) error {
	for range 100 {
		if _, _, err := s.run(st.tool, st.args...); err != nil {
			return err
		}
		if st.again == nil {
			return nil
		}
		if left, _, err := s.query(st.tool, st.again); err != nil || !left {
			return err
		}
	}
	return errors.New("the rule is still there after 100 deletions")
}

// query runs a read-only command whose exit code 1 means the rule or chain is not there.
func (s sys) query(tool string, args []string) (found bool, out string, err error) {
	out, code, err := s.run(tool, args...)
	switch code {
	case 0:
		return true, out, nil
	case 1:
		return false, out, nil
	}
	if err == nil {
		err = fmt.Errorf("%s %s: exit code %d", tool, show(args), code)
	}
	if !s.isRoot {
		err = fmt.Errorf("%w (reading the rules needs root: run the agent as root)", err)
	}
	return false, "", err
}

// plan reads the current state with one tool and returns the changes that bring it to the inputs.
func (in *input) plan(s sys, tool string) ([]step, error) {
	cmd := func(a ...string) []string { return slices.Concat(in.pre, []string{"-t", in.table}, a) }
	where := fmt.Sprintf("in table %s (%s)", in.table, tool)
	chain := []string{}
	if in.chain != "" {
		chain = []string{in.chain}
	}
	missing := fmt.Errorf("the chain %s does not exist %s", in.chain, where)
	switch {
	case in.flush:
		found, out, err := s.query(tool, cmd(slices.Concat([]string{"-S"}, chain)...))
		if err != nil || !found {
			return nil, cmp(err, missing)
		}
		for line := range strings.Lines(out) {
			if strings.HasPrefix(line, "-A ") {
				name := "every chain"
				if in.chain != "" {
					name = "chain " + in.chain
				}
				return []step{{what: "flush " + name + " " + where, tool: tool, args: cmd(slices.Concat([]string{"-F"}, chain)...)}}, nil
			}
		}
		return nil, nil
	case in.policy != "":
		found, out, err := s.query(tool, cmd("-S", in.chain))
		if err != nil || !found {
			return nil, cmp(err, missing)
		}
		first, _, _ := strings.Cut(out, "\n")
		f := strings.Fields(first)
		if len(f) != 3 || f[0] != "-P" {
			return nil, fmt.Errorf("the chain %s %s is not a built-in chain, so it has no policy", in.chain, where)
		}
		if f[2] == in.policy {
			return nil, nil
		}
		return []step{{what: fmt.Sprintf("set the policy of chain %s %s to %s (was %s)", in.chain, where, in.policy, f[2]),
			tool: tool, args: cmd("-P", in.chain, in.policy)}}, nil
	}

	rule := slices.Clone(in.rule)
	if i := slices.Index(rule, icmpFlag); i >= 0 && tool == "ip6tables" {
		rule[i] = "--icmpv6-type"
	}
	var steps []step
	exists := true
	if in.chainMgmt {
		var err error
		if exists, _, err = s.query(tool, cmd("-S", in.chain)); err != nil {
			return nil, err
		}
		switch {
		case in.state == "present" && !exists:
			steps = append(steps, step{what: "create chain " + in.chain + " " + where, tool: tool, args: cmd("-N", in.chain)})
		case in.state == "absent" && len(in.ruleInputs) == 0 && exists:
			return []step{{what: "delete chain " + in.chain + " " + where, tool: tool, args: cmd("-X", in.chain)}}, nil
		}
		if len(in.ruleInputs) == 0 {
			return steps, nil
		}
	}
	present := false
	if exists { // a chain that is still to be created holds no rule
		var err error
		if present, _, err = s.query(tool, cmd(slices.Concat([]string{"-C", in.chain}, rule)...)); err != nil {
			return nil, err
		}
	}
	desc := "rule " + show(rule)
	if len(rule) == 0 {
		desc = "a rule matching every packet"
	}
	desc += " in chain " + in.chain + " " + where
	switch {
	case in.state == "present" && !present:
		add := []string{"-A", in.chain}
		if in.action == "insert" {
			add = []string{"-I", in.chain}
			if in.ruleNum != "" {
				add = append(add, in.ruleNum)
			}
		}
		// iptables takes counters only when it adds a rule, so they are no part of the check.
		steps = append(steps, step{what: "add " + desc, tool: tool, args: cmd(slices.Concat(add, rule, in.counters)...)})
	case in.state == "absent" && present:
		steps = append(steps, step{what: "delete " + desc, tool: tool, args: cmd(slices.Concat([]string{"-D", in.chain}, rule)...),
			again: cmd(slices.Concat([]string{"-C", in.chain}, rule)...)})
	}
	return steps, nil
}

func cmp(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// show joins arguments for the log, quoting those with spaces.
func show(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = a
		if a == "" || strings.ContainsAny(a, " \"'\\") {
			q[i] = strconv.Quote(a)
		}
	}
	return strings.Join(q, " ")
}

func re(p string) func(string) bool { return regexp.MustCompile(p).MatchString }

// Every pattern starts with a letter, a digit, _ or [, so no value can pass for an option.
var (
	isChain    = re(`^[A-Za-z0-9_][A-Za-z0-9_.+:-]{0,27}$`)
	isProtoRe  = re(`^([A-Za-z][A-Za-z0-9-]{0,31}|[0-9]{1,3})$`)
	isHost     = re(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}(\.[A-Za-z0-9][A-Za-z0-9-]{0,62})*\.?$`)
	isFlags    = re(`^(?i:SYN|ACK|FIN|RST|URG|PSH|ALL|NONE)(,(?i:SYN|ACK|FIN|RST|URG|PSH|ALL|NONE))* (?i:SYN|ACK|FIN|RST|URG|PSH|ALL|NONE)(,(?i:SYN|ACK|FIN|RST|URG|PSH|ALL|NONE))*$`)
	isMatch    = re(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,28}$`)
	isLogLevel = re(`^(?i:[0-7]|emerg|alert|crit|error|warning|notice|info|debug)$`)
	isIface    = re(`^[A-Za-z0-9_][A-Za-z0-9_.:@-]{0,14}\+?$`)
	isCounters = re(`^[0-9]{1,20} [0-9]{1,20}$`)
	isDigits   = re(`^[0-9]{1,3}$`)
	isPortRe   = re(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}(:[A-Za-z0-9][A-Za-z0-9_-]{0,31})?$`)
	isToPortRe = re(`^[0-9]{1,5}(-[0-9]{1,5})?$`)
	isNAT      = re(`^[0-9A-Za-z\[][0-9A-Za-z.:\[\]-]{0,127}$`)
	isDSCP     = re(`^([0-9]{1,2}|0[xX][0-9A-Fa-f]{1,2})$`)
	isClass    = re(`^(?i:BE|EF|CS[0-7]|AF[1-4][1-3])$`)
	isCtstate  = re(`^(?i:INVALID|NEW|ESTABLISHED|RELATED|UNTRACKED|SNAT|DNAT)$`)
	isSet      = re(`^[A-Za-z0-9_][A-Za-z0-9_.:-]{0,30}$`)
	isSetFlags = re(`^(src|dst)(,(src|dst)){0,5}$`)
	isLimit    = re(`^[0-9]{1,9}(/(s|sec|second|m|min|minute|h|hour|d|day))?$`)
	isOwner    = re(`^([0-9]{1,10}(-[0-9]{1,10})?|[A-Za-z_][A-Za-z0-9_.-]{0,31}\$?)$`)
	isReject   = re(`^[A-Za-z][A-Za-z0-9-]{0,39}$`)
	isICMP     = re(`^([A-Za-z][A-Za-z0-9-]{0,39}|[0-9]{1,3}(/[0-9]{1,3})?)$`)
)

// isAddrs reads a comma list of addresses, networks (with a prefix length or an IPv4 mask) and host names.
func isAddrs(v string) bool {
	for _, a := range strings.Split(v, ",") {
		ip, mask, hasMask := strings.Cut(a, "/")
		if _, err := netip.ParseAddr(ip); err != nil {
			if hasMask || !isHost(ip) {
				return false
			}
			continue
		}
		if n, err := strconv.Atoi(mask); hasMask && !(isDigits(mask) && err == nil && n <= 128) && !isIP(mask) {
			return false
		}
	}
	return true
}

func isProto(v string) bool { return isProtoRe(v) && upTo(v, "", 255) }

func isPort(v string) bool { return isPortRe(v) && upTo(v, ":", 65535) }

func isToPorts(v string) bool { return isToPortRe(v) && upTo(v, "-", 65535) }

// upTo is false when a part of v between seps is a number above max.
func upTo(v, sep string, max int) bool {
	parts := []string{v}
	if sep != "" {
		parts = strings.Split(v, sep)
	}
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err == nil && n > max {
			return false
		}
	}
	return true
}

func isIP(v string) bool { a, err := netip.ParseAddr(v); return err == nil && a.Zone() == "" }

func isRange(v string) bool { a, b, ok := strings.Cut(v, "-"); return ok && isIP(a) && isIP(b) }

func isMark(v string) bool {
	n, err := strconv.ParseUint(v, 0, 8)
	return isDSCP(v) && err == nil && n <= 63
}

// isText is free text on one line: printable, at most max bytes, not starting with -.
func isText(max int) func(string) bool {
	return func(v string) bool {
		return len(v) <= max && utf8.ValidString(v) && !strings.HasPrefix(v, "-") &&
			!strings.ContainsFunc(v, unicode.IsControl)
	}
}

// val is a rule input; neg is a leading ! that negates it.
type val struct {
	neg bool
	v   string
}

// rules reads the rule inputs, keeping the first error and the names of the inputs that are set.
type rules struct {
	err error
	set []string
}

func (b *rules) one(name string, negOK bool, ok func(string) bool, what string) val {
	raw := task.Input(name)
	if raw == "" || b.err != nil {
		return val{}
	}
	b.set = append(b.set, name)
	x := val{v: raw}
	if rest, cut := strings.CutPrefix(raw, "!"); cut && negOK {
		x = val{true, strings.TrimSpace(rest)}
	}
	if x.v == "" || !ok(x.v) {
		b.err = fmt.Errorf("the input %s is %q, not %s", name, raw, what)
		return val{}
	}
	return x
}

func (b *rules) list(name string, ok func(string) bool, what string) []string {
	items := task.List(name)
	if len(items) == 0 || b.err != nil {
		return nil
	}
	b.set = append(b.set, name)
	for _, it := range items {
		if !ok(it) {
			b.err = fmt.Errorf("the input %s holds %q, not %s", name, it, what)
			return nil
		}
	}
	return items
}

func (b *rules) fail(format string, a ...any) {
	if b.err == nil {
		b.err = fmt.Errorf(format, a...)
	}
}

func read() (*input, error) {
	in := &input{}
	var err error
	choice := func(name, def string, options ...string) string {
		if err != nil {
			return ""
		}
		var v string
		if v, err = task.Choice(name, options...); v == "" {
			v = def
		}
		return v
	}
	in.table = choice("table", "filter", "filter", "nat", "mangle", "raw", "security")
	in.state = choice("state", "present", "present", "absent")
	in.action = choice("action", "append", "append", "insert")
	ver := choice("ipVersion", "ipv4", "ipv4", "ipv6", "both")
	frag := choice("fragment", "", "fragments", "notFragments")
	syn := choice("syn", "ignore", "ignore", "match", "negate")
	in.policy = choice("policy", "", "ACCEPT", "DROP", "QUEUE", "RETURN")
	if err != nil {
		return nil, err
	}
	in.tools = map[string][]string{"ipv4": {"iptables"}, "ipv6": {"ip6tables"}, "both": {"iptables", "ip6tables"}}[ver]
	if in.flush, _, err = task.Bool("flush"); err != nil {
		return nil, err
	}
	if in.chainMgmt, _, err = task.Bool("chainManagement"); err != nil {
		return nil, err
	}
	if _, _, err = task.Bool("numeric"); err != nil { // -S never looks names up, so numeric changes nothing
		return nil, err
	}
	in.chain = task.Input("chain")
	if in.chain != "" && !isChain(in.chain) {
		return nil, fmt.Errorf("the input chain is %q, not a chain name (up to 28 letters, digits, _ . + : or -, not starting with -)", in.chain)
	}
	if task.Input("wait") != "" {
		w, err := task.Int("wait", 0)
		if err != nil {
			return nil, err
		}
		if w < 0 || w > 3600 {
			return nil, fmt.Errorf("the input wait is %d, not a number of seconds from 0 to 3600", w)
		}
		in.pre = []string{"-w", strconv.Itoa(w)}
	}
	if task.Input("ruleNum") != "" {
		n, err := task.Int("ruleNum", 0)
		if err != nil {
			return nil, err
		}
		if n < 1 {
			return nil, fmt.Errorf("the input ruleNum is %d, not a rule number from 1", n)
		}
		if in.action != "insert" {
			return nil, errors.New("the input ruleNum only works with action insert")
		}
		in.ruleNum = strconv.Itoa(n)
	}

	b := &rules{}
	proto := b.one("protocol", true, isProto, "a protocol name or number")
	src := b.one("source", true, isAddrs, "addresses, networks or host names separated by commas")
	dst := b.one("destination", true, isAddrs, "addresses, networks or host names separated by commas")
	flags := b.one("tcpFlags", true, isFlags, "two comma lists of TCP flags, such as SYN,ACK,FIN,RST SYN")
	matches := b.list("match", isMatch, "a match extension name")
	jump := b.one("jump", false, isChain, "a target or chain name")
	gateway := b.one("gateway", false, isIP, "an IP address")
	logPrefix := b.one("logPrefix", false, isText(29), "text on one line of up to 29 bytes, not starting with -")
	logLevel := b.one("logLevel", false, isLogLevel, "a log level from 0 to 7 or emerg, alert, crit, error, warning, notice, info or debug")
	gotoChain := b.one("goto", false, isChain, "a chain name")
	inIf := b.one("inInterface", true, isIface, "an interface name")
	outIf := b.one("outInterface", true, isIface, "an interface name")
	counters := b.one("setCounters", false, isCounters, "two numbers, the packets and the bytes, such as 0 0")
	sport := b.one("sourcePort", true, isPort, "a port, a service name or a range such as 1024:65535")
	dport := b.one("destinationPort", true, isPort, "a port, a service name or a range such as 8000:8100")
	dports := b.list("destinationPorts", isPort, "a port, a service name or a range such as 8000:8100")
	toPorts := b.one("toPorts", false, isToPorts, "a port or a range such as 8080-8090")
	toDst := b.one("toDestination", false, isNAT, "an address with an optional port, such as 10.0.0.5:8080")
	toSrc := b.one("toSource", false, isNAT, "an address with an optional port, such as 192.0.2.1")
	dscp := b.one("setDscpMark", false, isMark, "a DSCP value from 0 to 63 or 0x00 to 0x3f")
	class := b.one("setDscpMarkClass", false, isClass, "a DSCP class such as EF, BE, CS1 or AF41")
	comment := b.one("comment", false, isText(256), "text on one line of up to 256 bytes, not starting with -")
	ctstate := b.list("ctstate", isCtstate, "INVALID, NEW, ESTABLISHED, RELATED, UNTRACKED, SNAT or DNAT")
	srcRange := b.one("srcRange", true, isRange, "an address range such as 192.0.2.1-192.0.2.9")
	dstRange := b.one("dstRange", true, isRange, "an address range such as 192.0.2.1-192.0.2.9")
	set := b.one("matchSet", true, isSet, "an ipset name")
	setFlags := b.one("matchSetFlags", false, isSetFlags, "src, dst or a comma list of them, such as src,dst")
	limit := b.one("limit", false, isLimit, "a rate such as 3/second, 10/minute or 100/hour")
	uid := b.one("uidOwner", true, isOwner, "a user name, a user ID or an ID range such as 1000-2000")
	gid := b.one("gidOwner", true, isOwner, "a group name, a group ID or an ID range such as 1000-2000")
	reject := b.one("rejectWith", false, isReject, "a reject answer such as icmp-port-unreachable or tcp-reset")
	icmp := b.one("icmpType", true, isICMP, "an ICMP type name or number, such as echo-request or 8")
	burst := ""
	if b.err == nil && task.Input("limitBurst") != "" {
		b.set = append(b.set, "limitBurst")
		n, err := task.Int("limitBurst", 0)
		if err != nil {
			return nil, err
		}
		if n < 1 {
			return nil, fmt.Errorf("the input limitBurst is %d, not a number from 1", n)
		}
		burst = strconv.Itoa(n)
	}
	if b.err != nil {
		return nil, b.err
	}
	if frag != "" {
		b.set = append(b.set, "fragment")
	}
	if syn != "ignore" {
		b.set = append(b.set, "syn")
	}
	in.ruleInputs = b.set

	switch {
	case in.flush && in.policy != "":
		b.fail("the inputs flush and policy cannot be used together")
	case (in.flush || in.policy != "") && len(b.set) > 0:
		b.fail("the input %s is a rule input, which cannot be used with flush or policy", b.set[0])
	case (in.flush || in.policy != "") && in.chainMgmt:
		b.fail("the input chainManagement cannot be used with flush or policy")
	case in.chain == "" && !in.flush:
		b.fail("the input chain is required, except with flush")
	case jump.v != "" && gotoChain.v != "":
		b.fail("set the input jump or the input goto, not both")
	case strings.EqualFold(jump.v, "TEE") != (gateway.v != ""):
		b.fail("the input gateway is needed with, and only with, jump TEE")
	case reject.v != "" && jump.v != "" && !strings.EqualFold(jump.v, "REJECT"):
		b.fail("the input rejectWith only works with jump REJECT, not %s", jump.v)
	case reject.v != "" && gotoChain.v != "":
		b.fail("the input rejectWith cannot be used with goto")
	case dscp.v != "" && class.v != "":
		b.fail("set the input setDscpMark or the input setDscpMarkClass, not both")
	case (set.v != "") != (setFlags.v != ""):
		b.fail("the inputs matchSet and matchSetFlags go together")
	case len(dports) > 15:
		b.fail("the input destinationPorts holds %d ports, more than the 15 multiport takes", len(dports))
	}
	if b.err != nil {
		return nil, b.err
	}
	if reject.v != "" && jump.v == "" {
		jump.v = "REJECT"
	}

	// The protocol's own options follow -p, every other match option its -m, and target options the target.
	var a []string
	put := func(x val, flag string, more ...string) {
		if x.v != "" {
			if x.neg {
				a = append(a, "!")
			}
			a = append(append(a, flag, x.v), more...)
		}
	}
	put(proto, "-p")
	put(sport, "--sport")
	put(dport, "--dport")
	if f := strings.Fields(flags.v); len(f) == 2 {
		put(val{flags.neg, f[0]}, "--tcp-flags", f[1])
	}
	switch syn {
	case "match":
		a = append(a, "--syn")
	case "negate":
		a = append(a, "!", "--syn")
	}
	put(icmp, icmpFlag)
	put(src, "-s")
	put(dst, "-d")
	put(inIf, "-i")
	put(outIf, "-o")
	switch frag {
	case "fragments":
		a = append(a, "-f")
	case "notFragments":
		a = append(a, "!", "-f")
	}
	loaded := map[string]bool{}
	for _, m := range matches {
		loaded[strings.ToLower(m)] = true
		a = append(a, "-m", m)
	}
	need := func(m string) {
		if !loaded[m] {
			loaded[m] = true
			a = append(a, "-m", m)
		}
	}
	if len(dports) > 0 {
		need("multiport")
		a = append(a, "--dports", strings.Join(dports, ","))
	}
	if len(ctstate) > 0 {
		flag := "--ctstate"
		if loaded["state"] && !loaded["conntrack"] {
			flag = "--state"
		} else {
			need("conntrack")
		}
		a = append(a, flag, strings.ToUpper(strings.Join(ctstate, ",")))
	}
	if srcRange.v != "" || dstRange.v != "" {
		need("iprange")
		put(srcRange, "--src-range")
		put(dstRange, "--dst-range")
	}
	if set.v != "" {
		need("set")
		put(set, "--match-set", setFlags.v)
	}
	if limit.v != "" || burst != "" {
		need("limit")
		put(limit, "--limit")
		put(val{v: burst}, "--limit-burst")
	}
	if uid.v != "" || gid.v != "" {
		need("owner")
		put(uid, "--uid-owner")
		put(gid, "--gid-owner")
	}
	if comment.v != "" {
		need("comment")
		put(comment, "--comment")
	}
	put(jump, "-j")
	put(gotoChain, "-g")
	put(logPrefix, "--log-prefix")
	put(logLevel, "--log-level")
	put(toDst, "--to-destination")
	put(toSrc, "--to-source")
	put(toPorts, "--to-ports")
	put(dscp, "--set-dscp")
	put(class, "--set-dscp-class")
	put(gateway, "--gateway")
	put(reject, "--reject-with")
	in.rule = a
	if counters.v != "" {
		in.counters = append([]string{"-c"}, strings.Fields(counters.v)...)
	}
	return in, nil
}
