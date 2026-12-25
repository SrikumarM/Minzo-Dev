// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
)

type fake struct {
	conns    []conn
	err      error
	procs    map[uint32]proc
	elevated bool
	calls    []string
}

func (f *fake) Conns() ([]conn, error) {
	f.calls = append(f.calls, "conns")
	return f.conns, f.err
}

func (f *fake) Process(pid uint32) proc {
	f.calls = append(f.calls, "process")
	return f.procs[pid]
}

func (f *fake) Elevated() bool { return f.elevated }

var start = time.Date(2026, 12, 25, 13, 45, 7, 0, time.UTC)

func newFake() *fake {
	a := netip.MustParseAddr
	return &fake{elevated: true, conns: []conn{
		{"tcp", a("0.0.0.0"), 445, 2, 4},
		{"tcp", a("::"), 445, 2, 4},
		{"tcp", a("127.0.0.1"), 8090, 2, 1200},
		{"tcp", a("10.0.0.5"), 50000, 5, 1200},
		{"tcp", a("0.0.0.0"), 135, 2, 900},
		{"udp", a("0.0.0.0"), 53, 0, 1200},
		{"udp", a("fe80::1%12"), 546, 0, 900},
	}, procs: map[uint32]proc{
		4:    {Name: "System"},
		900:  {Name: "svchost.exe", User: `NT AUTHORITY\NETWORK SERVICE`, Start: start},
		1200: {Name: "minzo.exe", User: `MINZO-PC\mzagent`, Start: start},
	}}
}

func capture(t *testing.T, f *fake, in map[string]string) (error, map[string]string, string, map[string][]entry) {
	t.Helper()
	t.Setenv("MZ_TEMP", t.TempDir())
	t.Setenv("TZ", "UTC")
	for _, k := range []string{"dateFormat", "tcpFilter"} {
		t.Setenv("INPUT_"+task.EnvName(k), in[k])
	}
	var out bytes.Buffer
	task.Out = &out
	defer func() { task.Out = os.Stdout }()
	err := run(f)
	outs, logs := map[string]string{}, ""
	for _, line := range strings.Split(out.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "##mz[task.setvariable variable="); ok {
			k, v, _ := strings.Cut(rest, ";isOutput=true]")
			outs[k] = v
		} else if line != "" {
			logs += line + "\n"
		}
	}
	var res map[string][]entry
	if b, rerr := os.ReadFile(outs["resultFile"]); rerr == nil {
		if err := json.Unmarshal(b, &res); err != nil {
			t.Fatal(err)
		}
	}
	return err, outs, logs, res
}

func TestListen(t *testing.T) {
	time.Local = time.UTC
	f := newFake()
	err, outs, _, res := capture(t, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if outs["tcpCount"] != "4" || outs["udpCount"] != "2" || outs["tcpPorts"] != "135,445,8090" {
		t.Fatalf("outputs %v", outs)
	}
	first := res["tcpListen"][0]
	if first != (entry{"tcp", "0.0.0.0", 135, "Listen", 900, "svchost.exe", `NT AUTHORITY\NETWORK SERVICE`, "Fri Dec 25 13:45:07 2026"}) {
		t.Fatalf("first tcp entry %+v", first)
	}
	if u := res["udpListen"][1]; u.Address != "fe80::1%12" || u.State != "" || u.Port != 546 {
		t.Fatalf("udp entry %+v", u)
	}
	if sys := res["tcpListen"][1]; sys.Name != "System" || sys.Stime != "" {
		t.Fatalf("System entry %+v", sys)
	}
	// One process read per pid, not per port.
	if n := strings.Count(strings.Join(f.calls, ","), "process"); n != 3 {
		t.Fatalf("%d process reads: %q", n, f.calls)
	}
}

func TestFilterAndFormat(t *testing.T) {
	time.Local = time.UTC
	err, outs, _, res := capture(t, newFake(), map[string]string{"tcpFilter": "established, LISTEN", "dateFormat": "%Y-%m-%dT%H:%M:%S%z %% %s %j %u"})
	if err != nil {
		t.Fatal(err)
	}
	if outs["tcpCount"] != "5" || outs["tcpPorts"] != "135,445,8090,50000" {
		t.Fatalf("outputs %v", outs)
	}
	if s := res["tcpListen"][0].Stime; s != "2026-12-25T13:45:07+0000 % 1798206307 359 5" {
		t.Fatalf("stime %q", s)
	}
	_, outs, _, _ = capture(t, newFake(), map[string]string{"tcpFilter": "TimeWait"})
	if outs["tcpCount"] != "0" || outs["tcpPorts"] != "" || outs["udpCount"] != "2" {
		t.Fatalf("outputs %v", outs)
	}
}

func TestNotElevated(t *testing.T) {
	f := newFake()
	f.elevated = false
	_, _, logs, _ := capture(t, f, nil)
	if !strings.Contains(logs, "not running as administrator") {
		t.Fatalf("logs %q", logs)
	}
}

func TestReadError(t *testing.T) {
	f := newFake()
	f.err = errors.New("GetExtendedTcpTable: denied")
	err, outs, _, _ := capture(t, f, nil)
	if err == nil || !strings.Contains(err.Error(), "TCP and UDP tables") || len(outs) != 0 {
		t.Fatalf("err %v, outputs %v", err, outs)
	}
}

func le(b []byte, v uint32) []byte { return binary.LittleEndian.AppendUint32(b, v) }

// nport is a port as the tables keep it: network byte order in the low two bytes of a DWORD.
func nport(b []byte, p uint16) []byte { return append(b, byte(p>>8), byte(p), 0, 0) }

func TestParsers(t *testing.T) {
	tcp4 := le(nil, 1)
	tcp4 = le(tcp4, 2)                   // state Listen
	tcp4 = append(tcp4, 192, 168, 1, 10) // local address
	tcp4 = nport(tcp4, 8443)
	tcp4 = append(tcp4, 0, 0, 0, 0)
	tcp4 = nport(tcp4, 0)
	tcp4 = le(tcp4, 4242) // pid
	c, err := parseTCP4(tcp4)
	if err != nil || len(c) != 1 || c[0] != (conn{"tcp", netip.MustParseAddr("192.168.1.10"), 8443, 2, 4242}) {
		t.Fatalf("tcp4 %v %v", c, err)
	}

	ll := netip.MustParseAddr("fe80::abcd").As16()
	tcp6 := le(nil, 1)
	tcp6 = append(tcp6, ll[:]...)
	tcp6 = le(tcp6, 7) // scope
	tcp6 = nport(tcp6, 443)
	tcp6 = append(tcp6, make([]byte, 16)...)
	tcp6 = le(tcp6, 0)
	tcp6 = nport(tcp6, 0)
	tcp6 = le(tcp6, 5)  // Established
	tcp6 = le(tcp6, 77) // pid
	if c, err = parseTCP6(tcp6); err != nil || len(c) != 1 || c[0].Addr.String() != "fe80::abcd%7" || c[0].Port != 443 || c[0].State != 5 || c[0].PID != 77 {
		t.Fatalf("tcp6 %v %v", c, err)
	}

	udp4 := le(nil, 2)
	udp4 = append(udp4, 0, 0, 0, 0)
	udp4 = nport(udp4, 53)
	udp4 = le(udp4, 9)
	udp4 = append(udp4, 127, 0, 0, 1)
	udp4 = nport(udp4, 5353)
	udp4 = le(udp4, 10)
	if c, err = parseUDP4(udp4); err != nil || len(c) != 2 || c[1].Addr.String() != "127.0.0.1" || c[1].Port != 5353 || c[1].PID != 10 {
		t.Fatalf("udp4 %v %v", c, err)
	}

	any6 := [16]byte{}
	udp6 := le(nil, 1)
	udp6 = append(udp6, any6[:]...)
	udp6 = le(udp6, 3) // a scope on :: is not shown
	udp6 = nport(udp6, 500)
	udp6 = le(udp6, 11)
	if c, err = parseUDP6(udp6); err != nil || len(c) != 1 || c[0].Addr.String() != "::" || c[0].Port != 500 || c[0].PID != 11 {
		t.Fatalf("udp6 %v %v", c, err)
	}

	// A count past the data, or a table too short for its count, is an error, never a read past the end.
	for _, b := range [][]byte{nil, {1, 0}, le(nil, 2), le(append(le(nil, 2), make([]byte, tcp4Row)...), 0)} {
		if _, err := parseTCP4(b); err == nil {
			t.Errorf("parseTCP4(%v) gave no error", b)
		}
		if _, err := parseUDP6(b); err == nil {
			t.Errorf("parseUDP6(%v) gave no error", b)
		}
	}
	if c, err := parseTCP4(le(nil, 0)); err != nil || len(c) != 0 {
		t.Errorf("an empty table: %v %v", c, err)
	}
}

// FuzzParsers: any bytes give rows or an error, never a panic.
func FuzzParsers(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0})
	f.Add(append(le(nil, 1), make([]byte, tcp6Row)...))
	f.Fuzz(func(t *testing.T, b []byte) {
		parseTCP4(b)
		parseTCP6(b)
		parseUDP4(b)
		parseUDP6(b)
	})
}
