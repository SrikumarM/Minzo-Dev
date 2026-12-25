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

// fake keeps the WinHTTP setting and the Internet Options proxy in memory.
type fake struct {
	cur, ie               setting
	getErr, ieErr, setErr error
	ready                 error
	calls                 []string
}

func (f *fake) Get() (setting, error) { return f.cur, f.getErr }
func (f *fake) IE() (setting, error)  { return f.ie, f.ieErr }
func (f *fake) Set(s setting) error {
	f.calls = append(f.calls, "set "+s.String())
	if f.setErr != nil {
		return f.setErr
	}
	f.cur = s
	return nil
}
func (f *fake) Ready() error  { return f.ready }
func (f *fake) open() winhttp { return f }

func TestRun(t *testing.T) {
	named := setting{"proxy.example.com:8080", "<local>;*.example.com"}
	tests := []struct {
		name      string
		inputs    map[string]string
		cur, ie   setting
		checkOnly bool
		calls     string
		changed   bool
	}{
		{"set from direct", map[string]string{"proxy": "proxy.example.com:8080"}, setting{}, setting{}, false,
			`set proxy "proxy.example.com:8080"`, true},
		{"already set", map[string]string{"proxy": "proxy.example.com:8080", "bypass": "<LOCAL>\n*.example.com"}, named, setting{}, false, "", false},
		{"bypass differs", map[string]string{"proxy": "proxy.example.com:8080", "bypass": "<local>"}, named, setting{}, false,
			`set proxy "proxy.example.com:8080" bypassing "<local>"`, true},
		{"empty bypass removes it", map[string]string{"proxy": "proxy.example.com:8080"}, named, setting{}, false,
			`set proxy "proxy.example.com:8080"`, true},
		{"per protocol", map[string]string{"proxy": "HTTP=p1:8080; https=p2:8443", "bypass": "10.*, 192.168.*"}, setting{}, setting{}, false,
			`set proxy "http=p1:8080;https=p2:8443" bypassing "10.*;192.168.*"`, true},
		{"nothing given turns it off", map[string]string{}, named, setting{}, false, "set direct access", true},
		{"already direct", map[string]string{}, setting{}, setting{}, false, "", false},
		{"from ie", map[string]string{"source": "IE"}, setting{}, named, false, `set proxy "proxy.example.com:8080" bypassing "<local>;*.example.com"`, true},
		{"from ie already", map[string]string{"source": "ie"}, named, named, false, "", false},
		{"from ie without a proxy", map[string]string{"source": "ie"}, named, setting{}, false, "set direct access", true},
		{"checkOnly", map[string]string{"proxy": "[fd00::1]:3128"}, named, setting{}, true, "", true},
		{"checkOnly already", map[string]string{"proxy": "10.0.0.5:3128"}, setting{"10.0.0.5:3128", ""}, setting{}, true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			for k, v := range tt.inputs {
				t.Setenv("INPUT_"+task.EnvName(k), v)
			}
			f := &fake{cur: tt.cur, ie: tt.ie}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q\nwant  %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			if tt.checkOnly && tt.changed && !strings.Contains(out.String(), "Would set the WinHTTP proxy") {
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
	t.Setenv("INPUT_PROXY", "proxy:8080")
	f := &fake{getErr: boom}
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("get error: %v, calls %q", err, f.calls)
	}
	f = &fake{setErr: boom}
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, boom) || !strings.Contains(err.Error(), "WinHTTP") || !r.Changed {
		t.Errorf("set error: %v, changed %v", err, r.Changed)
	}
	// An agent that is not an administrator fails before the change, so the step reports none; checkOnly still does.
	f = &fake{ready: errAdmin}
	r = &task.Run{}
	if err := run(r, f.open); !errors.Is(err, errAdmin) || !strings.Contains(err.Error(), "WinHTTP") || r.Changed || len(f.calls) > 0 {
		t.Errorf("not admin: %v, changed %v, calls %q", err, r.Changed, f.calls)
	}
	r = &task.Run{CheckOnly: true}
	if err := run(r, f.open); err != nil || !r.Changed {
		t.Errorf("not admin, checkOnly: %v, changed %v", err, r.Changed)
	}
	t.Setenv("INPUT_PROXY", "")
	t.Setenv("INPUT_SOURCE", "ie")
	f = &fake{ieErr: boom}
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("ie error: %v, calls %q", err, f.calls)
	}
}

// TestLayout checks the structs match the Win32 ones on 64-bit Windows, as nothing here calls them.
func TestLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the layouts are written for 64-bit")
	}
	var p proxyInfo
	var c ieConfig
	for _, x := range []struct {
		what      string
		got, want uintptr
	}{
		{"WINHTTP_PROXY_INFO size", unsafe.Sizeof(p), 24},
		{"lpszProxy offset", unsafe.Offsetof(p.proxy), 8},
		{"lpszProxyBypass offset", unsafe.Offsetof(p.bypass), 16},
		{"WINHTTP_CURRENT_USER_IE_PROXY_CONFIG size", unsafe.Sizeof(c), 32},
		{"lpszAutoConfigUrl offset", unsafe.Offsetof(c.autoConfigURL), 8},
		{"lpszProxy offset", unsafe.Offsetof(c.proxy), 16},
		{"lpszProxyBypass offset", unsafe.Offsetof(c.bypass), 24},
	} {
		if x.got != x.want {
			t.Errorf("%s is %d, want %d", x.what, x.got, x.want)
		}
	}
}
