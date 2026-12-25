// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"unsafe"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the settings per connection in memory; "" is the LAN settings.
type fake struct {
	conns                   []string
	vals                    map[string]setting
	connErr, getErr, setErr error
	ready                   error
	calls                   []string
}

func (f *fake) Connections() ([]string, error)   { return f.conns, f.connErr }
func (f *fake) Get(conn string) (setting, error) { return f.vals[conn], f.getErr }
func (f *fake) Set(conn string, s setting) error {
	f.calls = append(f.calls, "set "+conn+": "+s.String())
	if f.setErr != nil {
		return f.setErr
	}
	f.vals[conn] = s
	return nil
}
func (f *fake) Ready() error { return f.ready }
func (f *fake) open() inet   { return f }

func TestRun(t *testing.T) {
	named := setting{false, "", "proxy.example.com:8080", "<local>"}
	tests := []struct {
		name      string
		inputs    map[string]string
		lan       setting
		checkOnly bool
		conn      string // the connection set
		calls     string
		changed   bool
	}{
		{"default is auto-detect only", map[string]string{}, setting{}, false, "", "set : auto-detect on, no setup script, no proxy", true},
		{"already auto-detect", map[string]string{}, setting{autoDetect: true}, false, "", "", false},
		{"fixed proxy", map[string]string{"autoDetect": "false", "proxy": "proxy.example.com:8080", "bypass": "<LOCAL>"}, setting{autoDetect: true}, false, "",
			`set : auto-detect off, no setup script, proxy "proxy.example.com:8080" bypassing "<local>"`, true},
		{"fixed proxy already", map[string]string{"autoDetect": "False", "proxy": "proxy.example.com:8080", "bypass": "<local>"}, named, false, "", "", false},
		{"empty proxy turns it off", map[string]string{"autoDetect": "false"}, named, false, "", "set : auto-detect off, no setup script, no proxy", true},
		{"setup script", map[string]string{"autoConfigUrl": "http://wpad.example.com/proxy.pac"}, named, false, "",
			`set : auto-detect on, setup script "http://wpad.example.com/proxy.pac", no proxy`, true},
		{"per protocol", map[string]string{"autoDetect": "false", "proxy": "http=a:80;https=b:443", "bypass": "*.corp, 10.*"}, setting{}, false, "",
			`set : auto-detect off, no setup script, proxy "http=a:80;https=b:443" bypassing "*.corp;10.*"`, true},
		{"vpn connection", map[string]string{"connection": "work vpn", "proxy": "p:3128"}, setting{}, false, "Work VPN",
			`set Work VPN: auto-detect on, no setup script, proxy "p:3128"`, true},
		{"checkOnly", map[string]string{"proxy": "p:3128"}, setting{}, true, "", "", true},
		{"checkOnly already", map[string]string{"autoDetect": "false", "proxy": "proxy.example.com:8080", "bypass": "<local>"}, named, true, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := &fake{conns: []string{"Work VPN", "Dial"}, vals: map[string]setting{"": tt.lan, "Work VPN": tt.lan}}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q\nwant  %q", got, tt.calls)
			}
			if tt.changed && !tt.checkOnly && f.vals[tt.conn] == tt.lan {
				t.Errorf("connection %q was not the one set", tt.conn)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would set the proxy of the LAN settings") {
				t.Errorf("checkOnly does not say what it would do:\n%s", out.String())
			}
			if !tt.checkOnly {
				r2, before := &task.Run{}, len(f.calls)
				if err := run(r2, f.open); err != nil || r2.Changed || len(f.calls) != before {
					t.Errorf("second run: err %v, changed %v, calls %q", err, r2.Changed, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	boom := errors.New("boom")
	f := &fake{getErr: boom, vals: map[string]setting{}}
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("get error: %v, calls %q", err, f.calls)
	}
	f = &fake{setErr: boom, vals: map[string]setting{}}
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, boom) || !strings.Contains(err.Error(), "LAN settings") || !r.Changed {
		t.Errorf("set error: %v, changed %v", err, r.Changed)
	}
	// A Windows that cannot set the proxy fails before the change, so the step reports none; checkOnly still does.
	f = &fake{ready: boom, vals: map[string]setting{}}
	r = &task.Run{}
	if err := run(r, f.open); !errors.Is(err, boom) || !strings.Contains(err.Error(), "LAN settings") || r.Changed || len(f.calls) > 0 {
		t.Errorf("not ready: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("not ready, checkOnly: %v, changed %v", err, r.Changed)
	}
	t.Setenv("INPUT_CONNECTION", "Home")
	for _, f := range []*fake{{conns: []string{"Work VPN"}, vals: map[string]setting{}}, {connErr: boom, vals: map[string]setting{}}} {
		r := &task.Run{}
		if err := run(r, f.open); err == nil || r.Changed || len(f.calls) > 0 {
			t.Errorf("unknown connection: %v, changed %v, calls %q", err, r.Changed, f.calls)
		} else if f.connErr == nil && !strings.Contains(err.Error(), `the input connection is "Home"`) {
			t.Errorf("unknown connection error does not name the input: %v", err)
		}
	}
}

func TestConfigURL(t *testing.T) {
	for _, v := range []string{"http://wpad/wpad.dat", "https://wpad.example.com:8443/proxy.pac?x=1", "HTTP://w/p.pac", "file:///C:/proxy/proxy.pac"} {
		if got, err := configURL(v); err != nil || got != v {
			t.Errorf("configURL(%q) = %q, %v", v, got, err)
		}
	}
	for _, v := range []string{"wpad.example.com/proxy.pac", "ftp://w/p.pac", "javascript:alert(1)", "http:///p.pac", "http://user:pw@w/p.pac",
		"http://w/a b.pac", "http://w/p.pac\n", "http://-w/p.pac", `http://w/"x"`, "http://w/`x`", "http://w/x|y", "http://w/" + strings.Repeat("a", 2048)} {
		if _, err := configURL(v); err == nil || !strings.Contains(err.Error(), "the input autoConfigUrl") {
			t.Errorf("configURL(%q) = %v", v, err)
		}
	}
}

// TestLayout checks the structs match the Win32 ones on 64-bit Windows, as nothing here calls them.
func TestLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the layouts are written for 64-bit")
	}
	var o perConnOption
	var l perConnList
	var e rasEntryName
	for _, x := range []struct {
		what      string
		got, want uintptr
	}{
		{"INTERNET_PER_CONN_OPTIONW size", unsafe.Sizeof(o), 16},
		{"Value offset", unsafe.Offsetof(o.value), 8},
		{"INTERNET_PER_CONN_OPTION_LISTW size", unsafe.Sizeof(l), 32},
		{"pszConnection offset", unsafe.Offsetof(l.connection), 8},
		{"dwOptionCount offset", unsafe.Offsetof(l.count), 16},
		{"dwOptionError offset", unsafe.Offsetof(l.errorOption), 20},
		{"pOptions offset", unsafe.Offsetof(l.options), 24},
		{"RASENTRYNAMEW size", unsafe.Sizeof(e), 1048},
		{"dwFlags offset", unsafe.Offsetof(e.flags), 520},
		{"szPhonebookPath offset", unsafe.Offsetof(e.phonebook), 524},
	} {
		if x.got != x.want {
			t.Errorf("%s is %d, want %d", x.what, x.got, x.want)
		}
	}
}
