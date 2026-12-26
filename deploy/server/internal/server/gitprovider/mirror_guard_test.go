// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"minzo.dev/minzo/internal/safedial"
	"minzo.dev/minzo/internal/server/gitprovider/gittest"
)

// A host that redirects git elsewhere gets an error, and the second host sees no request, so the
// connection's token never reaches it.
func TestRedirectNotFollowed(t *testing.T) {
	target := gittest.New(t, "")
	target.Repo(t, "team/app").Commit("main", "first", map[string]string{"a.txt": "a"})
	redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer redirector.Close()
	r, err := NewRemote(GenericGit, redirector.URL, "team/app.git", Auth{Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	// httptest servers share one certificate, so the target's CA file trusts the redirector too.
	m := (&Mirrors{Dir: t.TempDir(), CAFile: target.CAFile}).Mirror(1, r)
	if _, err := m.LsRemote(context.Background(), ""); err == nil {
		t.Fatal("ls-remote through a redirect succeeded, want an error")
	}
	if reqs := target.Requests(); len(reqs) != 0 {
		t.Fatalf("the redirect target got %d requests, want none: %+v", len(reqs), reqs)
	}
}

// With the outbound guard on, git never reaches a loopback host, by address or by name.
func TestGuardRefusesLoopback(t *testing.T) {
	srv := gittest.New(t, "")
	srv.Repo(t, "team/app").Commit("main", "first", map[string]string{"a.txt": "a"})
	safedial.SetForTest(false)
	t.Cleanup(func() { safedial.SetForTest(true) })
	for _, base := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		r, err := NewRemote(GenericGit, base, "team/app.git", Auth{})
		if err != nil {
			t.Fatal(err)
		}
		m := (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(1, r)
		if _, err := m.LsRemote(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "does not connect to") {
			t.Errorf("ls-remote of %s = %v, want the guard's refusal", base, err)
		}
	}
	if reqs := srv.Requests(); len(reqs) != 0 {
		t.Fatalf("the loopback host got %d requests, want none", len(reqs))
	}
}

func TestPinHost(t *testing.T) {
	safedial.SetForTest(false)
	t.Cleanup(func() { safedial.SetForTest(true) })
	for raw, ok := range map[string]bool{
		"https://169.254.169.254/":  false, // cloud metadata
		"https://[::1]:8443/":       false,
		"https://0.0.0.0/":          false,
		"https://localhost/":        false,
		"https://10.1.2.3/":         true, // a private git host stays allowed
		"https://192.168.0.9:8443/": true,
	} {
		u, _ := url.Parse(raw)
		if _, err := pinHost(context.Background(), u); (err == nil) != ok {
			t.Errorf("pinHost(%s) = %v, want allowed %v", raw, err, ok)
		}
	}
}

// git connects to the address the guard checked, not to a second lookup of its own: example.com
// answers here with the loopback test host, which real DNS never names.
func TestGitUsesPinnedAddress(t *testing.T) {
	srv := gittest.New(t, "")
	srv.Repo(t, "team/app").Commit("main", "first", map[string]string{"a.txt": "a"})
	lookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	t.Cleanup(func() { lookupNetIP = net.DefaultResolver.LookupNetIP })
	// The test certificate names example.com.
	r, err := NewRemote(GenericGit, strings.Replace(srv.URL, "127.0.0.1", "example.com", 1), "team/app.git", Auth{})
	if err != nil {
		t.Fatal(err)
	}
	m := (&Mirrors{Dir: t.TempDir(), CAFile: srv.CAFile}).Mirror(1, r)
	if refs, err := m.LsRemote(context.Background(), ""); err != nil || refs["refs/heads/main"] == "" {
		t.Fatalf("ls-remote through the pinned address = %v, %v", refs, err)
	}
}

// The credential is scoped to the remote's origin, and redirects and other protocols are off.
func TestEnvScopesHeader(t *testing.T) {
	env, err := (&Mirrors{}).env(context.Background(), Remote{URL: "https://10.1.2.3:8443/team/app.git", header: "Authorization: Bearer x"})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(env, "\n")
	for _, want := range []string{"=http.https://10.1.2.3:8443/.extraHeader\n", "=http.followRedirects\n", "=protocol.allow\n"} {
		if !strings.Contains(all+"\n", want) {
			t.Errorf("env has no %q:\n%s", want, all)
		}
	}
	for _, kv := range env {
		if strings.HasSuffix(kv, "=http.extraHeader") {
			t.Errorf("env sets a global http.extraHeader: %s", kv)
		}
	}
}
