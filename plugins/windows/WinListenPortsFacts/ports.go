// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"minzo.dev/plugins/internal/infoout"
	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/check"
)

// conn is one row of the TCP or UDP table.
type conn struct {
	Proto string // tcp or udp
	Addr  netip.Addr
	Port  uint16
	State uint32 // MIB_TCP_STATE; 0 for udp
	PID   uint32
}

// proc is what can be read about a process; User and Start stay empty when the agent's account may not open it.
type proc struct {
	Name, User string
	Start      time.Time
}

// system is every read WinListenPortsFacts makes.
type system interface {
	Conns() ([]conn, error)
	Process(pid uint32) proc
	Elevated() bool
}

// tcpStates by MIB_TCP_STATE number; Bound is a state Windows reports only outside this table.
var tcpStates = map[uint32]string{1: "Closed", 2: "Listen", 3: "SynSent", 4: "SynReceived", 5: "Established", 6: "FinWait1",
	7: "FinWait2", 8: "CloseWait", 9: "Closing", 10: "LastAck", 11: "TimeWait", 12: "DeleteTCB", 100: "Bound"}

// Row sizes of the owner-pid tables (MIB_TCPROW_OWNER_PID, MIB_TCP6ROW_OWNER_PID, MIB_UDPROW_OWNER_PID, MIB_UDP6ROW_OWNER_PID).
const (
	tcp4Row = 24
	tcp6Row = 56
	udp4Row = 12
	udp6Row = 28
)

// port reads a port as the tables keep it: in network byte order in the low 16 bits of a DWORD.
func port(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }

// rows checks a table's entry count against its length and returns the rows after the count.
func rows(b []byte, size int) ([]byte, int, error) {
	if len(b) < 4 {
		return nil, 0, fmt.Errorf("the table is %d bytes, too short for its entry count", len(b))
	}
	n := int(binary.LittleEndian.Uint32(b))
	if n > (len(b)-4)/size {
		return nil, 0, fmt.Errorf("the table says %d entries but holds %d bytes", n, len(b))
	}
	return b[4:], n, nil
}

func v6(b []byte, scope uint32) netip.Addr {
	a := netip.AddrFrom16([16]byte(b[:16]))
	if scope != 0 && a.Is6() && (a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast()) {
		a = a.WithZone(strconv.FormatUint(uint64(scope), 10))
	}
	return a
}

// parseTCP4 reads MIB_TCPTABLE_OWNER_PID: state, local address, local port, remote address, remote port, pid.
func parseTCP4(b []byte) ([]conn, error) {
	r, n, err := rows(b, tcp4Row)
	var out []conn
	for i := 0; i < n; i++ {
		x := r[i*tcp4Row:]
		out = append(out, conn{"tcp", netip.AddrFrom4([4]byte(x[4:8])), port(x[8:]), binary.LittleEndian.Uint32(x), binary.LittleEndian.Uint32(x[20:])})
	}
	return out, err
}

// parseTCP6 reads MIB_TCP6TABLE_OWNER_PID: local address, scope, port, remote address, scope, port, state, pid.
func parseTCP6(b []byte) ([]conn, error) {
	r, n, err := rows(b, tcp6Row)
	var out []conn
	for i := 0; i < n; i++ {
		x := r[i*tcp6Row:]
		out = append(out, conn{"tcp", v6(x, binary.LittleEndian.Uint32(x[16:])), port(x[20:]), binary.LittleEndian.Uint32(x[48:]), binary.LittleEndian.Uint32(x[52:])})
	}
	return out, err
}

// parseUDP4 reads MIB_UDPTABLE_OWNER_PID: local address, local port, pid.
func parseUDP4(b []byte) ([]conn, error) {
	r, n, err := rows(b, udp4Row)
	var out []conn
	for i := 0; i < n; i++ {
		x := r[i*udp4Row:]
		out = append(out, conn{"udp", netip.AddrFrom4([4]byte(x[:4])), port(x[4:]), 0, binary.LittleEndian.Uint32(x[8:])})
	}
	return out, err
}

// parseUDP6 reads MIB_UDP6TABLE_OWNER_PID: local address, scope, port, pid.
func parseUDP6(b []byte) ([]conn, error) {
	r, n, err := rows(b, udp6Row)
	var out []conn
	for i := 0; i < n; i++ {
		x := r[i*udp6Row:]
		out = append(out, conn{"udp", v6(x, binary.LittleEndian.Uint32(x[16:])), port(x[20:]), 0, binary.LittleEndian.Uint32(x[24:])})
	}
	return out, err
}

// layouts are the strftime codes dateFormat takes, as Go time layouts; nil entries are computed.
var layouts = map[byte]string{'Y': "2006", 'y': "06", 'm': "01", 'd': "02", 'e': "_2", 'H': "15", 'I': "03", 'M': "04",
	'S': "05", 'p': "PM", 'b': "Jan", 'h': "Jan", 'B': "January", 'a': "Mon", 'A': "Monday", 'z': "-0700", 'Z': "MST",
	'c': "Mon Jan _2 15:04:05 2006", 'F': "2006-01-02", 'T': "15:04:05", 'D': "01/02/06", 'R': "15:04", 'x': "01/02/06",
	'X': "15:04:05", 'j': "002", 's': "", 'u': "", 'w': "", '%': ""}

// strftime formats t with the codes of layouts; it was checked by checkFormat.
func strftime(f string, t time.Time) string {
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 == len(f) {
			b.WriteByte(f[i])
			continue
		}
		i++
		switch c := f[i]; c {
		case '%':
			b.WriteByte('%')
		case 's':
			b.WriteString(strconv.FormatInt(t.Unix(), 10))
		case 'u':
			b.WriteString(strconv.Itoa((int(t.Weekday())+6)%7 + 1))
		case 'w':
			b.WriteString(strconv.Itoa(int(t.Weekday())))
		default:
			b.WriteString(t.Format(layouts[c]))
		}
	}
	return b.String()
}

func checkFormat(f string) error {
	if err := check.Line("dateFormat", f); err != nil {
		return err
	}
	if len(f) > 200 {
		return fmt.Errorf("the input dateFormat is %d characters, more than 200", len(f))
	}
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			continue
		}
		if i+1 == len(f) {
			return fmt.Errorf("the input dateFormat %q ends with a lone %%; write %%%% for a %% sign", f)
		}
		i++
		if _, ok := layouts[f[i]]; !ok {
			return fmt.Errorf("the input dateFormat %q has %%%c, which is not one of the codes it takes", f, f[i])
		}
	}
	return nil
}

type inputs struct {
	format string
	states map[uint32]bool
}

func readInputs() (inputs, error) {
	in := inputs{format: task.Input("dateFormat"), states: map[uint32]bool{}}
	if in.format == "" {
		in.format = "%c"
	}
	if err := checkFormat(in.format); err != nil {
		return in, err
	}
	filter := task.List("tcpFilter")
	if len(filter) == 0 {
		filter = []string{"Listen"}
	}
	for _, s := range filter {
		found := false
		for n, name := range tcpStates {
			if strings.EqualFold(s, name) {
				in.states[n], found = true, true
			}
		}
		if !found {
			return in, fmt.Errorf("the input tcpFilter has %q, which is not one of Listen, Established, SynSent, SynReceived, FinWait1, FinWait2, CloseWait, Closing, LastAck, TimeWait, Closed, DeleteTCB or Bound", s)
		}
	}
	return in, nil
}

type entry struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     uint16 `json:"port"`
	State    string `json:"state,omitempty"`
	PID      uint32 `json:"pid"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Stime    string `json:"stime"`
}

func run(s system) error {
	in, err := readInputs()
	if err != nil {
		return err
	}
	conns, err := s.Conns()
	if err != nil {
		return fmt.Errorf("read the TCP and UDP tables: %w", err)
	}
	procs := map[uint32]proc{}
	tcp, udp := []entry{}, []entry{}
	for _, c := range conns {
		if c.Proto == "tcp" && !in.states[c.State] {
			continue
		}
		p, ok := procs[c.PID]
		if !ok {
			p = s.Process(c.PID)
			procs[c.PID] = p
		}
		e := entry{Protocol: c.Proto, Address: c.Addr.String(), Port: c.Port, PID: c.PID, Name: p.Name, User: p.User}
		if !p.Start.IsZero() {
			e.Stime = strftime(in.format, p.Start.Local())
		}
		if c.Proto == "tcp" {
			e.State = tcpStates[c.State]
			tcp = append(tcp, e)
		} else {
			udp = append(udp, e)
		}
	}
	order := func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), strings.Compare(a.Address, b.Address), cmp.Compare(a.PID, b.PID), strings.Compare(a.State, b.State))
	}
	slices.SortFunc(tcp, order)
	slices.SortFunc(udp, order)
	var ports []string
	for _, e := range tcp {
		if p := strconv.Itoa(int(e.Port)); len(ports) == 0 || ports[len(ports)-1] != p { // tcp is sorted by port
			ports = append(ports, p)
		}
	}
	outs := map[string]string{"tcpCount": strconv.Itoa(len(tcp)), "udpCount": strconv.Itoa(len(udp))}
	if list := strings.Join(ports, ","); len(list) <= 2048 {
		outs["tcpPorts"] = list
	} else {
		task.Log("The %d TCP ports are too many for the tcpPorts output; they are in json and resultFile", len(ports))
	}
	if !s.Elevated() {
		task.Log("The agent is not running as administrator, so the user and start time of other accounts' processes are left empty")
	}
	task.Log("Found %d TCP entries on %d ports and %d UDP ports", len(tcp), len(ports), len(udp))
	return infoout.Write("WinListenPortsFacts", map[string]any{"tcpListen": tcp, "udpListen": udp}, outs)
}
