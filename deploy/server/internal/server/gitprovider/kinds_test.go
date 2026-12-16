// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"encoding/base64"
	"strings"
	"testing"
)

func basic(userPass string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(userPass))
}

func TestNewRemote(t *testing.T) {
	tests := []struct {
		kind, url, path string
		auth            Auth
		wantURL         string
		wantHeader      string
	}{
		{GitHub, "https://github.com", "acme/app", Auth{Token: "t1"},
			"https://github.com/acme/app.git", basic("x-access-token:t1")},
		{GitLab, "https://gitlab.example.com/scm", "group/sub/app.git", Auth{Token: "t2"},
			"https://gitlab.example.com/scm/group/sub/app.git", basic("oauth2:t2")},
		{MSGit, "https://host.example.com/acme", "Platform/My App", Auth{Token: "t3"},
			"https://host.example.com/acme/Platform/_git/My%20App", basic(":t3")},
		{GenericGit, "https://git.example.com", "team/app.git", Auth{Token: "t4"},
			"https://git.example.com/team/app.git", "Authorization: Bearer t4"},
		{GenericGit, "https://git.example.com", "team/app", Auth{Username: "u", Password: "p"},
			"https://git.example.com/team/app", basic("u:p")},
		{GenericGit, "https://git.example.com", "team/app", Auth{},
			"https://git.example.com/team/app", ""},
	}
	for _, tt := range tests {
		r, err := NewRemote(tt.kind, tt.url, tt.path, tt.auth)
		if err != nil {
			t.Errorf("%s %s: %v", tt.kind, tt.path, err)
			continue
		}
		if r.URL != tt.wantURL || r.header != tt.wantHeader {
			t.Errorf("%s %s: URL %q header %q; want %q and %q", tt.kind, tt.path, r.URL, r.header, tt.wantURL, tt.wantHeader)
		}
		if r.String() != tt.wantURL {
			t.Errorf("%s: String() = %q, want the clone URL only", tt.kind, r.String())
		}
	}
}

func TestNewRemoteRefuses(t *testing.T) {
	for _, tt := range []struct{ kind, url, path string }{
		{GenericGit, "https://git.example.com", ""},
		{GenericGit, "https://git.example.com", "/abs/app"},
		{GenericGit, "https://git.example.com/a/b", "../../other/app"},
		{GenericGit, "https://git.example.com", "team/%2e%2e/app"},
		{GenericGit, "https://git.example.com", `team\app`},
		{GenericGit, "https://git.example.com", "evil.example.com@team/app"},
		{GenericGit, "https://git.example.com", "team/app?x=1"},
		{GenericGit, "https://git.example.com", "team/app#x"},
		{GenericGit, "https://git.example.com", "https://evil.example.com/app"},
		{GenericGit, "http://git.example.com", "team/app"},
		{GenericGit, "https://user:pw@git.example.com", "team/app"},
		{MSGit, "https://host.example.com/acme", "app"},
		{MSGit, "https://host.example.com/acme", "Platform/a/b"},
		{"registry", "https://reg.example.com", "team/app"},
	} {
		if r, err := NewRemote(tt.kind, tt.url, tt.path, Auth{Token: "t"}); err == nil {
			t.Errorf("%s %q at %q: accepted as %s", tt.kind, tt.path, tt.url, r.URL)
		}
	}
}

func TestCheckRef(t *testing.T) {
	for ref, ok := range map[string]bool{
		"refs/heads/main":               true,
		"refs/heads/release/2026/q4":    true,
		"refs/tags/v1.0":                true,
		"refs/pull/7/head":              true,
		"refs/merge-requests/7/head":    true,
		"main":                          false,
		"--output=/tmp/x":               false,
		"refs/heads/-x":                 false,
		"refs/heads/a..b":               false,
		"refs/heads/a.lock":             false,
		"refs/heads/.hidden":            false,
		"refs/heads/a b":                false,
		"refs/heads/a~1":                false,
		"refs/heads/a^":                 false,
		"refs/heads/a:b":                false,
		"refs/heads/a*":                 false,
		"refs/heads/a@{1}":              false,
		"refs/heads/":                   false,
		"refs//heads":                   false,
		"refs/heads/a.":                 false,
		"refs/heads/a\\b":               false,
		"refs/heads/a\nrefs/heads/b":    false,
		"refs/heads/feature/x?":         false,
		"refs/heads/feature/[x]":        false,
		"refs/heads/feature/\x7fdelete": false,
	} {
		if err := CheckRef(ref); (err == nil) != ok {
			t.Errorf("CheckRef(%q) = %v, want ok %v", ref, err, ok)
		}
	}
}

func TestValidSHA(t *testing.T) {
	for s, ok := range map[string]bool{
		"0123456789abcdef0123456789abcdef01234567":  true,
		"0123456789ABCDEF0123456789abcdef01234567":  false,
		"0123456789abcdef0123456789abcdef0123456":   false,
		"0123456789abcdef0123456789abcdef012345678": false,
		"--upload-pack=x":                           false,
	} {
		if ValidSHA(s) != ok {
			t.Errorf("ValidSHA(%q) = %v", s, !ok)
		}
	}
}

// The web UI holds none of this text (ADR 0026): it prints what GET /api/connection-kinds serves,
// so a kind with an empty field leaves a picker or the kinds page with nothing to show.
func TestKindInfosAreComplete(t *testing.T) {
	for _, k := range KindInfos {
		if k.Kind == "" || k.Label == "" || k.Description == "" || k.Details == "" {
			t.Errorf("connection kind %+v has an empty field", k)
		}
	}
}

func TestCheckAuth(t *testing.T) {
	token, userPass, none := Auth{Token: "t"}, Auth{Username: "u", Password: "p"}, Auth{}
	tests := []struct {
		kind string
		auth Auth
		ok   bool
	}{
		{GitHub, token, true}, {GitHub, userPass, false}, {GitHub, none, false},
		{GitLab, token, true}, {MSGit, token, true}, {MSGit, userPass, false},
		{GenericGit, token, true}, {GenericGit, userPass, true}, {GenericGit, none, true},
		{GenericGit, Auth{Username: "u"}, false}, {GenericGit, Auth{Token: "t", Username: "u", Password: "p"}, false},
		{"registry", userPass, true}, {"registry", token, false},
		{"generic", token, true}, {"generic", userPass, true}, {"generic", none, false},
		{"generic", Auth{Token: "t", Headers: "X-Api-Key: k"}, true}, {"generic", Auth{Headers: "Authorization: ApiKey k"}, true},
		{"generic", Auth{Token: "t", Headers: "authorization: x"}, false}, {"generic", Auth{Headers: "Bad Name: x"}, false},
		{"generic", Auth{Headers: "\n"}, false}, {"registry", Auth{Username: "u", Password: "p", Headers: "X-A: b"}, false},
		{"cloud", token, false},
	}
	for _, tt := range tests {
		if err := CheckAuth(tt.kind, tt.auth); (err == nil) != tt.ok {
			t.Errorf("CheckAuth(%s, %+v) = %v, want ok %v", tt.kind, tt.auth, err, tt.ok)
		}
	}
}

func TestPullHeadRef(t *testing.T) {
	for kind, want := range map[string]string{
		GitHub:     "refs/pull/7/head",
		GitLab:     "refs/merge-requests/7/head",
		MSGit:      "refs/heads/feature/login",
		GenericGit: "",
	} {
		if got := PullHeadRef(kind, 7, "refs/heads/feature/login"); got != want {
			t.Errorf("PullHeadRef(%s) = %q, want %q", kind, got, want)
		}
	}
}

// TestAConnection: a message names a kind as the pickers do, not by the stored value.
func TestAConnection(t *testing.T) {
	for kind, want := range map[string]string{GitHub: "a github connection", MSGit: "an " + MSGitLabel + " connection"} {
		if got := AConnection(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
	if err := CheckAuth(MSGit, Auth{}); err == nil || !strings.Contains(err.Error(), "auth of an "+MSGitLabel+" connection must be") {
		t.Errorf("CheckAuth: %v", err)
	}
}
