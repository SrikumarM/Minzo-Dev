// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
)

// fake keeps the settings in memory; profilesDiffer says whether the other profiles lag behind.
type fake struct {
	geo            int
	format         string
	next, now      string
	profilesDiffer bool
	noRights       bool
	readErr        error
	writeErr       error
	notAdmin       bool
	calls          []string
}

func (f *fake) ValidGeo(id int) bool { return id < 100000 }
func (f *fake) ValidLocale(n string) bool {
	return n != "xx-ZZ"
}
func (f *fake) Geo() (int, error)       { return f.geo, f.readErr }
func (f *fake) Format() (string, error) { return f.format, f.readErr }
func (f *fake) change(c string) error {
	f.calls = append(f.calls, c)
	return f.writeErr
}
func (f *fake) SetGeo(id int) error {
	if err := f.change("geo"); err != nil {
		return err
	}
	f.geo, f.profilesDiffer = id, true
	return nil
}
func (f *fake) SetFormat(n string) error {
	if err := f.change("format " + n); err != nil {
		return err
	}
	f.format, f.profilesDiffer = n, true
	return nil
}
func (f *fake) SystemLocale() (string, string, error) { return f.next, f.now, f.readErr }
func (f *fake) SetSystemLocale(n string) error {
	if err := f.change("system " + n); err != nil {
		return err
	}
	f.next = n
	return nil
}
func (f *fake) ProfileDiffs() ([]string, error) {
	if f.noRights {
		return nil, errNoRights
	}
	if f.profilesDiffer {
		return []string{"the default profile (3 values)"}, nil
	}
	return nil, nil
}
func (f *fake) CopyToProfiles() error {
	if err := f.change("copy"); err != nil {
		return err
	}
	f.profilesDiffer = false
	return nil
}
func (f *fake) Elevated() bool         { return !f.notAdmin }
func (f *fake) open() (machine, error) { return f, nil }

func newFake() *fake { return &fake{geo: 242, format: "en-GB", next: "en-GB", now: "en-GB"} }

func setInputs(t *testing.T, in map[string]string) {
	for k, v := range in {
		t.Setenv("INPUT_"+task.EnvName(k), v)
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name      string
		start     func(*fake)
		inputs    map[string]string
		checkOnly bool
		calls     string
		changed   bool
		reboot    string
	}{
		{"all as wanted", nil, map[string]string{"location": "242", "format": "en-GB", "unicodeLanguage": "en-GB", "copySettings": "true"}, false, "", false, "false"},
		{"locale case does not matter", nil, map[string]string{"format": "EN-gb", "unicodeLanguage": "en-gb"}, false, "", false, "false"},
		{"location", nil, map[string]string{"location": "244"}, false, "geo", true, "false"},
		{"format", nil, map[string]string{"format": "de-DE"}, false, "format de-DE", true, "false"},
		{"system locale needs a restart", nil, map[string]string{"unicodeLanguage": "ja-JP"}, false, "system ja-JP", true, "true"},
		{"system locale already pending", func(f *fake) { f.next = "ja-JP" }, map[string]string{"unicodeLanguage": "ja-JP"}, false, "", false, "true"},
		{"back to the active locale", func(f *fake) { f.next = "ja-JP" }, map[string]string{"unicodeLanguage": "en-GB"}, false, "system en-GB", true, "false"},
		{"copy after a change", nil, map[string]string{"format": "de-DE", "copySettings": "true"}, false, "format de-DE|copy", true, "true"},
		{"copy alone", func(f *fake) { f.profilesDiffer = true }, map[string]string{"copySettings": "true"}, false, "copy", true, "true"},
		{"copy false alone with a format", nil, map[string]string{"format": "en-GB", "copySettings": "false"}, false, "", false, "false"},
		{"everything", nil, map[string]string{"location": "12", "format": "en-AU", "unicodeLanguage": "en-AU", "copySettings": "true"}, false, "geo|format en-AU|system en-AU|copy", true, "true"},
		{"checkOnly everything", nil, map[string]string{"location": "12", "format": "en-AU", "unicodeLanguage": "en-AU"}, true, "", true, "true"},
		{"checkOnly copy", func(f *fake) { f.profilesDiffer = true }, map[string]string{"copySettings": "true"}, true, "", true, "true"},
		{"checkOnly copy without rights", func(f *fake) { f.profilesDiffer = true; f.noRights = true }, map[string]string{"copySettings": "true"}, true, "", false, "false"},
		{"checkOnly as wanted", nil, map[string]string{"location": "242"}, true, "", false, "false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			task.Out = &out
			setInputs(t, tt.inputs)
			f := newFake()
			if tt.start != nil {
				tt.start(f)
			}
			r := &task.Run{CheckOnly: tt.checkOnly}
			if err := run(r, f.open); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.calls, "|"); got != tt.calls {
				t.Errorf("calls %q, want %q", got, tt.calls)
			}
			if r.Changed != tt.changed {
				t.Errorf("changed %v, want %v", r.Changed, tt.changed)
			}
			for _, o := range []string{"rebootRequired", "restartNeeded"} {
				if want := o + ";isOutput=true]" + tt.reboot; !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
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

func TestRealRunWithoutRightsFails(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"copySettings": "true"})
	f := newFake()
	f.noRights = true
	if err := run(&task.Run{}, f.open); !errors.Is(err, errNoRights) || len(f.calls) > 0 {
		t.Errorf("err %v, calls %q", err, f.calls)
	}
}

func TestUnknownToWindows(t *testing.T) {
	task.Out = io.Discard
	for in, want := range map[string]string{"location": "the input location is 123456", "format": "the input format is \"xx-ZZ\"", "unicodeLanguage": "the input unicodeLanguage is \"xx-ZZ\""} {
		t.Run(in, func(t *testing.T) {
			v := "xx-ZZ"
			if in == "location" {
				v = "123456"
			}
			setInputs(t, map[string]string{in: v})
			for _, checkOnly := range []bool{false, true} {
				f := newFake()
				r := &task.Run{CheckOnly: checkOnly}
				if err := run(r, f.open); err == nil || !strings.Contains(err.Error(), want) || len(f.calls) > 0 || r.Changed {
					t.Errorf("checkOnly %v: err %v, calls %q", checkOnly, err, f.calls)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	task.Out = io.Discard
	setInputs(t, map[string]string{"location": "12", "unicodeLanguage": "ja-JP"})
	boom := errors.New("boom")
	f := newFake()
	f.readErr = boom
	if err := run(&task.Run{}, f.open); !errors.Is(err, boom) || len(f.calls) > 0 {
		t.Errorf("read error: %v", err)
	}
	f = newFake()
	f.writeErr = boom
	r := &task.Run{}
	if err := run(r, f.open); !errors.Is(err, boom) || !r.Changed {
		t.Errorf("write error: %v", err)
	}
}

func TestDiffValues(t *testing.T) {
	src := map[string]regValue{"\x00sLongDate": {1, []byte("a")}, "Geo\x00Nation": {1, []byte("242")}, "\x00iDate": {4, []byte{1, 0, 0, 0}}, "\x00same": {1, []byte("x")}}
	dst := map[string]regValue{"\x00sLongDate": {1, []byte("b")}, "\x00iDate": {1, []byte{1, 0, 0, 0}}, "\x00same": {1, []byte("x")}, "\x00extra": {1, nil}}
	if got, want := diffValues(src, dst), []string{"\x00iDate", "\x00sLongDate", "Geo\x00Nation"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := diffValues(src, src); got != nil {
		t.Errorf("same trees differ: %q", got)
	}
}

// TestNotAdmin: the system locale and the copy to the other profiles need an administrator; without one the
// step fails before that change, reporting no change, while checkOnly reports it. The agent account's own
// settings need none.
func TestNotAdmin(t *testing.T) {
	task.Out = io.Discard
	for _, tt := range []struct {
		inputs map[string]string
		want   error
	}{
		{map[string]string{"unicodeLanguage": "ja-JP"}, errLocaleAdmin},
		{map[string]string{"copySettings": "true"}, errCopyAdmin},
	} {
		setInputs(t, map[string]string{"location": "", "format": "", "unicodeLanguage": "", "copySettings": ""})
		setInputs(t, tt.inputs)
		f := newFake()
		f.notAdmin, f.profilesDiffer = true, true
		r := &task.Run{}
		if err := run(r, f.open); !errors.Is(err, tt.want) || r.Changed || len(f.calls) > 0 {
			t.Errorf("%v: err %v, changed %v, calls %q", tt.inputs, err, r.Changed, f.calls)
		}
		r = &task.Run{CheckOnly: true}
		if err := run(r, f.open); err != nil || !r.Changed {
			t.Errorf("%v checkOnly: err %v, changed %v", tt.inputs, err, r.Changed)
		}
	}
	setInputs(t, map[string]string{"location": "12", "format": "en-AU", "unicodeLanguage": "", "copySettings": ""})
	f := newFake()
	f.notAdmin = true
	if err := run(&task.Run{}, f.open); err != nil || strings.Join(f.calls, "|") != "geo|format en-AU" {
		t.Errorf("own settings: err %v, calls %q", err, f.calls)
	}
}
