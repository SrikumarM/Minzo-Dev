// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"minzo.dev/minzo/internal/server/auth"
)

// field is one key of a JSON object body and its raw JSON value, kept in order so a body can hold
// a key twice.
type field struct{ key, raw string }

func objectText(fs []field) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		k, _ := json.Marshal(f.key)
		parts[i] = string(k) + ":" + f.raw
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func rawString(s string) string { b, _ := json.Marshal(s); return string(b) }

// oddValues replace a field's value: other JSON types, and strings a person pastes by mistake.
var oddValues = []string{
	`123`, `-1`, `0`, `1.5`, `1e309`, `true`, `false`, `null`, `[]`, `{}`, `[1,2]`, `{"a":1}`, `""`, `" "`,
	rawString(strings.Repeat("a", 10<<10)), rawString(strings.Repeat("ü", 70)), rawString("a\x00b"), `"a\\u0000b"`,
	`"\ud800"`, rawString("ｐｌａｔｆｏｒｍ"), rawString("рlatform"), rawString("../x"), rawString("..."), rawString("-x"),
	rawString("a b"), rawString("x\r\ny"), rawString("\u202eevil"), rawString("zero\u200bwidth"), rawString("%00"),
	rawString("<script>"), rawString("'; DROP TABLE projects; --"), rawString("${{ secrets.x }}"), rawString("🚀"),
}

// mutate changes body by one to three random edits: drop a field, change a value's type or text,
// duplicate a key, add an unknown key, change a key's case, or break the JSON text.
func mutate(rng *rand.Rand, valid []field) string {
	fs := slices.Clone(valid)
	for range 1 + rng.IntN(3) {
		i := rng.IntN(max(len(fs), 1))
		switch op := rng.IntN(8); {
		case op == 0 && len(fs) > 0:
			fs = slices.Delete(fs, i, i+1)
		case op <= 2 && len(fs) > 0:
			fs[i].raw = oddValues[rng.IntN(len(oddValues))]
		case op == 3 && len(fs) > 0:
			fs = append(fs, field{fs[i].key, oddValues[rng.IntN(len(oddValues))]})
		case op == 4:
			fs = append(fs, field{"extra" + strconv.Itoa(rng.IntN(9)), oddValues[rng.IntN(len(oddValues))]})
		case op == 5 && len(fs) > 0:
			fs[i].key = strings.ToUpper(fs[i].key)
		case op == 6:
			text := objectText(fs)
			return text[:rng.IntN(len(text))]
		case op == 7:
			return "[" + objectText(fs) + "]"
		}
	}
	return objectText(fs)
}

// TestRandomBodies sends 300 random mutations of a valid body to each of five routes. Each answer
// must be one the route documents, never a 5xx; a 4xx must change nothing; a 2xx must have stored
// a name the route's rule allows. MZ_NEG_SEED repeats a run, through scripts/dev.sh as
// MZ_DEV_ARGS='-e MZ_NEG_SEED=<seed>'.
func TestRandomBodies(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("MZ_NEG_SEED"); s != "" {
		var err error
		if seed, err = strconv.ParseUint(s, 10, 64); err != nil {
			t.Fatalf("MZ_NEG_SEED=%q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("seed %d; repeat with MZ_NEG_SEED=%d", seed, seed)
		}
	})
	rng := rand.New(rand.NewPCG(seed, seed))
	n := newNegEnv(t)
	expires := rawString(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	nameOK := func(key string, rule func(string) bool) func(map[string]any) bool {
		return func(m map[string]any) bool { s, _ := m[key].(string); return rule(s) }
	}
	routes := []struct {
		name, path string
		valid      []field
		allowed    []int
		stored     func(map[string]any) bool // checks a 2xx answer
		anon       bool
	}{
		{"project", "/api/projects", []field{{"name", `"shop"`}},
			[]int{201, 400, 409}, nameOK("name", nameRule.MatchString), false},
		{"pool", "/api/pools", []field{{"name", `"mac"`}, {"description", `"Mac hosts"`}},
			[]int{201, 400, 409}, nameOK("name", nameRule.MatchString), false},
		{"regtoken", "/api/regtokens", []field{{"name", `"build hosts"`}, {"allowedPools", `["linux"]`}, {"expiresAt", expires},
			{"maxUses", `5`}, {"startDisabled", `false`}},
			[]int{201, 400}, nameOK("name", func(s string) bool {
				return s != "" && utf8.RuneCountInString(s) <= 100 && !strings.ContainsRune(s, 0)
			}), false},
		{"user", "/api/users", []field{{"username", `"new.user"`}, {"displayName", `"New User"`}, {"email", `"new@example.com"`},
			{"roles", `[{"role":"viewer"}]`}},
			// 202: the change waits for approval (docs/api/rest.md#approval-requests), named by its username.
			[]int{201, 202, 400, 409}, func(m map[string]any) bool {
				u, _ := m["user"].(map[string]any)
				if a, ok := m["approvalRequest"].(map[string]any); ok {
					u = map[string]any{"username": a["name"]}
				}
				if u == nil {
					u = m
				}
				s, _ := u["username"].(string)
				return auth.UsernameRule.MatchString(s)
			}, false},
		{"login", "/api/auth/login", []field{{"username", `"neg.admin"`}, {"password", rawString(password("neg.admin"))}},
			[]int{200, 400, 401, 429}, func(map[string]any) bool { return true }, true},
	}
	for _, rt := range routes {
		for i := range 300 {
			body := mutate(rng, rt.valid)
			r := req{method: "POST", path: rt.path, body: body, cookie: n.cookie, csrf: true}
			if rt.anon {
				r.cookie = ""
			}
			n.addr++
			r.addr = fmt.Sprintf("10.88.%d.%d", n.addr/250, n.addr%250+1)
			before := n.state(t)
			got := n.do(r)
			shown := body
			if len(shown) > 160 {
				shown = shown[:160] + "…"
			}
			where := fmt.Sprintf("seed %d, %s body %d %q", seed, rt.name, i, shown)
			switch {
			case got.Code >= 500 || !slices.Contains(rt.allowed, got.Code):
				t.Errorf("%s: status %d, want one of %v: %.300s", where, got.Code, rt.allowed, got.Body.String())
			case got.Code >= 400:
				if p := refusal(got, rt.allowed, "", ""); p != "" {
					t.Errorf("%s: %s", where, p)
				}
				if d := stateDiff(before, n.state(t)); d != "" {
					t.Errorf("%s: refused with %d but stored state changed: %s", where, got.Code, d)
				}
			default:
				var m map[string]any
				if json.Unmarshal(got.Body.Bytes(), &m) != nil || !rt.stored(m) {
					t.Errorf("%s: accepted with %d a value the rule refuses: %.300s", where, got.Code, got.Body.String())
				}
				if rt.name == "login" && got.Code == http.StatusOK && strings.Contains(got.Body.String(), password("neg.admin")) {
					t.Errorf("%s: the login answer echoes the password", where)
				}
			}
		}
	}
}
