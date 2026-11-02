// SPDX-License-Identifier: Apache-2.0

package expr

import (
	"errors"
	"strings"
	"testing"
)

// TestCompileTimeEval has one or more rows per function and per rule in docs/expressions.md,
// evaluated as ${{ }}.
func TestCompileTimeEval(t *testing.T) {
	runEval(t, CompileTime, []evalCase{
		// Literals and access.
		{"true", "true"},
		{"FALSE", "false"},
		{"null", "null"},
		{"42", "n:42"},
		{"-3", "n:-3"},
		{"2.5", "n:2.5"},
		{"'refs/heads/main'", "'refs/heads/main'"},
		{"'it''s'", "'it's'"},
		{"1.2.3", "v1.2.3"},
		{"variables['Build.SourceBranch']", "'refs/heads/main'"},
		{"VARIABLES['build.sourcebranch']", "'refs/heads/main'"},
		{"parameters.appName", "'My.App'"},
		{"parameters.APPNAME", "'My.App'"},
		{"parameters.environments[0].name", "'staging'"},
		{"parameters.environments[1]['tags']", "'iis,web'"},
		{"parameters.environments[2]", "undefined"},
		{"parameters.environments[-1]", "undefined"},
		{"parameters.missing", "undefined"},
		{"parameters.missing.deeper", "undefined"},
		{"nosuchname", "error: unrecognized value 'nosuchname'"},
		{"parameter.appName", "error: unrecognized value 'parameter'"},
		{"parameters.environments.*.name", "['staging', 'production']"},
		{"parameters.settings.*", "[n:1, 'x']"},
		{"parameters.regions[0]", "'kul'"},
		{"dependencies.Build.result", "'Succeeded'"},
		{"dependencies.Version.outputs['calc.semver']", "'1.4.7'"},
		{"stageDependencies.Build.Compile.outputs['meta.packageName']", "'MyApp.zip'"},

		// Logical.
		{"and(true, true)", "true"},
		{"and(true, false)", "false"},
		{"and(true, true, '')", "false"},
		{"and(1, 'x', parameters.deploy)", "true"},
		{"or(false, false)", "false"},
		{"or(false, 'x')", "true"},
		{"or(eq(parameters.env, 'staging'), eq(parameters.env, 'production'))", "true"},
		{"or(true, gt(1, 'a'))", "true"},
		{"and(false, nosuchfunction())", "error: unknown function 'nosuchfunction'"},
		{"and(false, gt(1, 'a'))", "false"},
		{"not(true)", "false"},
		{"not('')", "true"},
		{"not(variables['deploy'])", "false"},
		{"xor(parameters.useCache, parameters.cleanBuild)", "true"},
		{"xor(true, true)", "false"},
		{"xor(false, false)", "false"},
		{"and(true)", "error: and() takes at least 2 arguments, not 1"},
		{"or(true)", "error: or() takes at least 2 arguments, not 1"},
		{"not(true, false)", "error: not() takes 1 argument, not 2"},
		{"xor(true)", "error: xor() takes 2 arguments, not 1"},

		// Comparison and coercion.
		{"eq(variables['Build.Reason'], 'IndividualCI')", "true"},
		{"eq('ABC', 'abc')", "true"},
		{"eq(1, '01')", "true"},
		{"eq(1, 'one')", "false"},
		{"ne(1, 'one')", "true"},
		{"eq('1', 1)", "true"},
		{"eq(variables['Build.IsRedeploy'], true)", "false"},
		{"eq(variables['Build.IsRedeploy'], false)", "true"},
		{"eq(true, 'yes')", "true"},
		{"eq(true, '')", "false"},
		{"eq(null, null)", "true"},
		{"eq(null, '')", "true"},
		{"ne(parameters.missing, '')", "false"},
		{"eq(null, 'x')", "false"},
		{"eq(null, 0)", "false"},
		{"eq(parameters.nothing, parameters.missing)", "true"},
		{"eq(parameters.regions, parameters.regions)", "false"},
		{"eq(1.2.3, '1.2.3')", "true"},
		{"eq(1.2.3, '1.2.3.0')", "true"},
		{"eq(1.2.3, 1)", "false"},
		{"ne(variables['Build.Reason'], 'PullRequest')", "true"},
		{"ne('a', 'A')", "false"},
		// Only ASCII letters fold, so a lookalike branch name never matches.
		{"eq('refs/heads/maın', 'refs/heads/main')", "false"},
		{"startsWith('refs/heads/releſe/x', 'refs/heads/release/')", "false"},
		{"eq('été', 'ÉTÉ')", "false"},
		{"contains('Refs/Heads/Main', 'heads/main')", "true"},
		{"eq('refs/heads/ma0131n', 'refs/heads/main')", "false"},                 // dotless i: only ASCII letters fold
		{"startsWith('refs/heads/rele017fe/x', 'refs/heads/release/')", "false"}, // long s
		{"eq('00e9t00e9', '00c9T00c9')", "false"},
		{"gt('a', 1)", "true"},
		{"gt(1, 'a')", "error: gt() cannot compare number '1' with string 'a'"},
		{"gt(variables['count'], 5)", "false"},
		{"lt(5, variables['count'])", "true"},
		{"gt(length(parameters.environments), 1)", "true"},
		{"ge(2, 2)", "true"},
		{"ge(1, 2)", "false"},
		{"lt(1, 2)", "true"},
		{"lt(2, 2)", "false"},
		{"le(2, 2)", "true"},
		{"le(3, 2)", "false"},
		{"gt('b', 'A')", "true"},
		{"lt('a', 'B')", "true"},
		{"gt(1.10.0, '1.9.9')", "true"},
		{"lt(parameters.minVersion, '1.2.10')", "true"},
		{"gt(1.2.3, 'abc')", "error: cannot compare version"},
		{"gt(true, false)", "true"},
		{"lt(parameters.regions, 1)", "error: cannot compare array"},
		{"gt(null, null)", "false"},
		{"ge(null, null)", "true"},
		{"eq(1)", "error: eq() takes 2 arguments, not 1"},

		// Membership.
		{"in(variables['Build.Reason'], 'IndividualCI', 'BatchedCI')", "true"},
		{"in('pr', 'IndividualCI', 'BatchedCI')", "false"},
		{"in('a')", "error: in() takes at least 2 arguments"},
		{"notIn(parameters.env, 'production', 'dr')", "false"},
		{"notin('qa', 'production', 'dr')", "true"},
		{"contains('Fix bug [skip deploy]', '[SKIP DEPLOY]')", "true"},
		{"contains('abc', 'd')", "false"},
		{"contains(parameters.regions, 'kul')", "error: contains() needs text for argument 1, not array"},
		{"containsValue(parameters.regions, 'KUL')", "true"},
		{"containsValue(parameters.regions, 'pen')", "false"},
		{"containsValue(parameters.settings, 'x')", "true"},
		{"containsValue(parameters.settings, 1)", "true"},
		{"containsValue('abc', 'a')", "false"},

		// String.
		{"startsWith(variables['Build.SourceBranch'], 'REFS/HEADS/')", "true"},
		{"startsWith('main', 'refs/')", "false"},
		{"endsWith('src/App.csproj', '.CSPROJ')", "true"},
		{"endsWith('App.sln', '.csproj')", "false"},
		{"lower(parameters.appName)", "'my.app'"},
		{"upper(parameters.env)", "'PRODUCTION'"},
		{"lower(5)", "'5'"},
		{"upper(true)", "'TRUE'"},
		{"trim(variables['rawTag'])", "'v1'"},
		{"trim('')", "''"},
		{"replace(parameters.appName, '.', '-')", "'My-App'"},
		{"replace('aAa', 'a', 'b')", "'bAb'"},
		{"replace('abc', '', 'x')", "'abc'"},
		{"lower(replace(parameters.appName, '.', '-'))", "'my-app'"},
		{"split('a,b', ',')", "['a', 'b']"},
		{"split('a,,b', ',')", "['a', '', 'b']"},
		{"split('abc', '')", "['abc']"},
		{"split('', ',')", "['']"},
		{"join(',', split('a,b', ','))", "'a,b'"},
		{"join(';', parameters.regions)", "'kul;sin'"},
		{"join(',', parameters.environments.*.name)", "'staging,production'"},
		{"join('-', 'solo')", "'solo'"},
		{"join(',', parameters.environments)", "error: join() cannot join element 0, a object"},
		{"format('{0}-{1}', 'a', 2)", "'a-2'"},
		{"format('{0} on {1}', parameters.appName, join(',', parameters.regions))", "'My.App on kul,sin'"},
		{"format('{{literal}} {0}', 'x')", "'{literal} x'"},
		{"format('{1}{0}{1}', 'a', 'b')", "'bab'"},
		{"format('it''s {0}', parameters.appName)", "'it's My.App'"},
		{"format('none')", "'none'"},
		{"format('{0}', true)", "'True'"},
		{"format('{2}', 'a')", "error: format() placeholder '{2}' has no argument"},
		{"format('{x}', 'a')", "error: is not a number"},
		{"format('{0', 'a')", "error: no closing '}'"},
		{"format('a}b')", "error: '}' with no opening '{'"},
		{"format('{}', 'a')", "error: empty placeholder"},
		{"format('{0}', parameters.regions)", "error: format() cannot insert a array"},

		// Collections and values.
		{"length('héllo')", "n:5"},
		{"length(parameters.environments)", "n:2"},
		{"length(parameters.settings)", "n:2"},
		{"length(parameters.missing)", "n:0"},
		{"length(5)", "error: length() needs a string, array or object, not number"},
		{"coalesce(variables['empty'], parameters.missing, 'http://localhost/health')", "'http://localhost/health'"},
		{"coalesce(null, 0)", "n:0"},
		{"coalesce('', null)", "''"},
		{"coalesce(parameters.appName, 'x')", "'My.App'"},
		{"convertToJson(parameters.settings)", `'{"a":1,"b":"x"}'`},
		{"convertToJson(parameters.regions)", `'["kul","sin"]'`},
		{"convertToJson('a')", `'"a"'`},
		{"iif(eq(parameters.env, 'production'), 'Release', 'Debug')", "'Release'"},
		{"iif('', 'yes', 'no')", "'no'"},
		{"iif(true, 'yes', gt(1, 'a'))", "'yes'"},

		// Runtime-only functions are rejected at compile time.
		{"succeeded()", "error: succeeded() is runtime only"},
		{"failed('Test')", "error: failed() is runtime only"},
		{"succeededOrFailed()", "error: succeededOrFailed() is runtime only"},
		{"always()", "error: always() is runtime only"},
		{"canceled()", "error: canceled() is runtime only"},
		{"counter('x', 0)", "error: counter() is runtime only"},
		{"and(true, succeeded())", "error: succeeded() is runtime only"},
		{"nosuchfunction(1)", "error: unknown function 'nosuchfunction'"},
		{"EQ('a', 'A')", "true"},
		{"ConvertToJSON(1)", "'1'"},
	})
}

// TestRuntimeEval covers the runtime-only functions, answered by the fakes.
func TestRuntimeEval(t *testing.T) {
	runEval(t, Runtime, []evalCase{
		{"succeeded()", "true"},
		{"failed()", "false"},
		{"failed('Test')", "true"},
		{"failed('Build')", "false"},
		{"succeededOrFailed()", "true"},
		{"always()", "true"},
		{"canceled()", "false"},
		{"and(succeeded(), eq(variables['Build.SourceBranch'], 'refs/heads/main'))", "true"},
		{"counter(variables['Build.SourceBranch'], 5)", "n:5"},
		{"counter('x', 'seed')", "error: counter() needs a number seed"},
		{"counter('x')", "error: counter() takes 2 arguments, not 1"},
		{"succeeded(parameters.regions)", "error: succeeded() needs text for argument 1, not array"},
		{"ne(variables['Build.Reason'], 'PullRequest')", "true"},
	})
}

func TestStatusNamesReachProvider(t *testing.T) {
	st := &fakeStatus{}
	n, _ := Parse("and(succeeded('Build', 'Test'), failed())")
	if _, err := Eval(n, &Env{Mode: Runtime, Status: st}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(st.calls, " "); got != "succeeded(Build,Test) failed()" {
		t.Fatalf("calls = %s", got)
	}
}

func TestCounterGrows(t *testing.T) {
	env := &Env{Mode: Runtime, Counter: &fakeCounter{}}
	n, _ := Parse("counter('1.4', 0)")
	for want := 0; want < 3; want++ {
		v, err := Eval(n, env)
		if err != nil || render(v) != "n:"+FormatNumber(float64(want)) {
			t.Fatalf("run %d: got %s, %v", want, render(v), err)
		}
	}
}

func TestProvidersMissingOrFailing(t *testing.T) {
	boom := errors.New("store is down")
	tests := []struct {
		src  string
		env  Env
		pos  int
		want string
	}{
		{"succeeded()", Env{Mode: Runtime}, 0, "succeeded() is not available here"},
		{"counter('x', 0)", Env{Mode: Runtime}, 0, "counter() is not available here"},
		{"and(true, Failed('Build'))", Env{Mode: Runtime, Status: &fakeStatus{err: boom}}, 10, "Failed(): store is down"},
		{"counter('x', 0)", Env{Mode: Runtime, Counter: &fakeCounter{err: boom}}, 0, "counter(): store is down"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			n, err := Parse(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Eval(n, &tt.env)
			var e *Error
			if !errors.As(err, &e) || e.Pos != tt.pos || e.Msg != tt.want {
				t.Fatalf("got %v, want *Error at %d %q", err, tt.pos, tt.want)
			}
		})
	}
}

// TestArityShapes keeps lookupFunction's messages right: a function takes an exact count or a
// minimum with no maximum.
func TestArityShapes(t *testing.T) {
	for name, fn := range functions {
		if fn.min != fn.max && fn.max >= 0 {
			t.Errorf("%s takes %d to %d arguments; lookupFunction has no message for a range", name, fn.min, fn.max)
		}
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		src  string
		mode Mode
		want string // "" for no error
	}{
		{"and(succeeded(), eq(variables['x'], 'y'))", Runtime, ""},
		{"and(succeeded(), eq(variables['x'], 'y'))", CompileTime, "succeeded() is runtime only"},
		{"eq(1)", Runtime, "eq() takes 2 arguments"},
		{"nosuch(1)", Runtime, "unknown function 'nosuch'"},
		{"a[nosuch()]", Runtime, "unknown function 'nosuch'"},
		{"parameters.envs.*.name", CompileTime, ""},
		{"nosuch(1).name", Runtime, "unknown function 'nosuch'"},
		{"split(succeeded(), ',').*", CompileTime, "succeeded() is runtime only"},
		{"nosuch(1)[0]", Runtime, "unknown function 'nosuch'"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			n, err := Parse(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			err = Check(n, tt.mode)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestExpandedTextCap: a short expression that would build a huge string fails before
// building it.
func TestExpandedTextCap(t *testing.T) {
	big := String(strings.Repeat("a", 1000))
	names := func(n string) (Value, bool) { return big, strings.EqualFold(n, "x") }
	tests := []string{
		"replace(replace(replace(x, 'a', x), 'a', x), 'a', x)",
		"format('{0}{0}{0}', x)",
		"join(x, split(replace(x, 'a', 'a,'), ','))",
		"upper(replace(x, 'a', x))",
	}
	for _, src := range tests {
		t.Run(src, func(t *testing.T) {
			n, err := Parse(src)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Eval(n, &Env{Names: names, MaxText: 2500})
			if err == nil || !strings.Contains(err.Error(), "left under the expanded text limit") {
				t.Fatalf("got %v, want the expanded text limit error", err)
			}
		})
	}
	n, _ := Parse("replace(replace(x, 'a', x), 'a', x)")
	if _, err := Eval(n, &Env{Names: names}); err == nil {
		t.Fatal("a 1 GB result must fail under the default cap")
	}
	// split and convertToJson stop before building an oversized result.
	commas := String(strings.Repeat(",", MaxItems))
	both := func(n string) (Value, bool) {
		if strings.EqualFold(n, "commas") {
			return commas, true
		}
		return names(n)
	}
	// split reads 1,002 (x, '' and one per value) and convertToJson reads the 1,002 of the
	// one-element array, which leaves 996 for its 1,002-character result.
	for src, tt := range map[string]struct {
		max  int
		want string
	}{
		"split(commas, ',')":          {0, "split() would make 100001 items; the limit is 100000"},
		"convertToJson(split(x, ''))": {3000, "convertToJson() would build more than the 996 characters left under the expanded text limit"},
		"convertToJson(parameters)":   {1001, "unrecognized value 'parameters'"},
	} {
		n, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Eval(n, &Env{Names: both, MaxText: tt.max}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", src, err, tt.want)
		}
	}
	// Every argument a function reads and every string it builds spend the budget: upper(x)
	// reads 1,001 (x and one per value) and builds 1,000, so 2,001 passes and 2,000 fails.
	n, _ = Parse("upper(x)")
	env := &Env{Names: names, MaxText: 2001}
	if v, err := Eval(n, env); err != nil || len(v.StringValue()) != 1000 || env.Built != 2001 {
		t.Fatalf("upper exactly at the budget must pass: %v, built %d", err, env.Built)
	}
	if _, err := Eval(n, &Env{Names: names, MaxText: 2000}); err == nil || !strings.Contains(err.Error(), "upper() would build 1000 characters, more than the 999 left") {
		t.Fatalf("got %v, want upper to pass the budget", err)
	}
	// A comparison that only reads still spends the budget.
	n, _ = Parse("contains(x, 'b')")
	if _, err := Eval(n, &Env{Names: names, MaxText: 1000}); err == nil || !strings.Contains(err.Error(), "contains() would read more than the 1000 characters left") {
		t.Fatalf("got %v, want contains to pass the budget", err)
	}
}
