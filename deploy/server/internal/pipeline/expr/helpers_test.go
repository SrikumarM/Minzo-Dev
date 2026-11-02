// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// render writes a value so tests can tell types apart: strings are quoted, numbers are
// prefixed n:, versions v.
func render(v Value) string {
	switch v.Kind() {
	case KindUndefined:
		return "undefined"
	case KindNull:
		return "null"
	case KindBool:
		return fmt.Sprint(v.BoolValue())
	case KindNumber:
		return "n:" + FormatNumber(v.NumberValue())
	case KindString:
		return "'" + v.StringValue() + "'"
	case KindVersion:
		return "v" + formatVersion(v.VersionParts())
	case KindArray:
		parts := make([]string, len(v.Elems()))
		for i, e := range v.Elems() {
			parts[i] = render(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case KindObject:
		var parts []string
		for i, k := range v.Object().Keys() {
			parts = append(parts, k+": "+render(v.Object().Values()[i]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "?"
}

func obj(kv ...any) Value {
	o := NewObject()
	for i := 0; i < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1].(Value))
	}
	return ObjectOf(o)
}

func strs(ss ...string) Value {
	vs := make([]Value, len(ss))
	for i, s := range ss {
		vs[i] = String(s)
	}
	return Array(vs...)
}

// testNames is the named-value context the evaluation tests share.
func testNames() func(string) (Value, bool) {
	root := obj(
		"variables", obj(
			"Build.SourceBranch", String("refs/heads/main"),
			"Build.Reason", String("IndividualCI"),
			"Build.IsRedeploy", String("False"),
			"count", String("10"),
			"owner", String("o'brien"),
			"rawTag", String("  v1  "),
			"empty", String(""),
			"deploy", String("false"),
		),
		"parameters", obj(
			"appName", String("My.App"),
			"env", String("production"),
			"environments", Array(
				obj("name", String("staging"), "tags", String("iis")),
				obj("name", String("production"), "tags", String("iis,web")),
			),
			"regions", strs("kul", "sin"),
			"deploy", Bool(true),
			"useCache", Bool(true),
			"cleanBuild", Bool(false),
			"retries", Number(3),
			"settings", obj("a", Number(1), "b", String("x")),
			"nothing", Null(),
			"minVersion", Version([]int{1, 2, 3}),
		),
		"dependencies", obj(
			"Build", obj("result", String("Succeeded")),
			"Version", obj("outputs", obj("calc.semver", String("1.4.7"))),
		),
		"stageDependencies", obj(
			"Build", obj("Compile", obj("outputs", obj("meta.packageName", String("MyApp.zip")))),
		),
	).Object()
	return root.Get
}

type fakeStatus struct {
	calls []string
	err   error
}

func (f *fakeStatus) Status(fn string, names []string) (bool, error) {
	f.calls = append(f.calls, fn+"("+strings.Join(names, ",")+")")
	if f.err != nil {
		return false, f.err
	}
	switch fn {
	case "succeeded", "always", "succeededOrFailed":
		return true, nil
	case "failed":
		return len(names) == 1 && names[0] == "Test", nil
	}
	return false, nil
}

type fakeCounter struct {
	next map[string]float64
	err  error
}

func (f *fakeCounter) Counter(prefix string, seed float64) (float64, error) {
	if f.err != nil {
		return 0, f.err
	}
	if f.next == nil {
		f.next = map[string]float64{}
	}
	n, ok := f.next[prefix]
	if !ok {
		n = seed
	}
	f.next[prefix] = n + 1
	return n, nil
}

type evalCase struct {
	expr string
	want string // render() of the result, or "error: <substring>"
}

// runEval evaluates each case in mode and compares render() output or the error text.
func runEval(t *testing.T, mode Mode, cases []evalCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			env := &Env{Mode: mode, Names: testNames(), Status: &fakeStatus{}, Counter: &fakeCounter{}}
			n, err := Parse(tc.expr)
			var v Value
			if err == nil {
				v, err = Eval(n, env)
			}
			if want, ok := strings.CutPrefix(tc.want, "error: "); ok {
				if err == nil {
					t.Fatalf("got %s, want an error containing %q", render(v), want)
				}
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not contain %q", err, want)
				}
				var e *Error
				if !errors.As(err, &e) {
					t.Fatalf("error %T is not *Error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := render(v); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
