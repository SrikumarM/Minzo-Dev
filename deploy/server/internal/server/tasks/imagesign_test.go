// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"strings"
	"testing"

	"github.com/batikair/pipelines/internal/pipeline/diag"
)

// TestImageSignCompile: command sign is a compile error, with plugin set or left to its default,
// because the only plugin needs a cloud connection; install and verify compile.
func TestImageSignCompile(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	task, err := c.Resolve("ImageSign@1")
	if err != nil {
		t.Fatal(err)
	}
	check := func(kv map[string]string) string {
		var in []InputValue
		for k, v := range kv {
			in = append(in, InputValue{Name: k, Value: v})
		}
		var l diag.List
		task.CheckInputs(in, diag.Pos{}, nil, &l)
		var msgs []string
		for _, d := range l.Items() {
			msgs = append(msgs, d.Message)
		}
		return strings.Join(msgs, "; ")
	}
	plugin := "it reaches the key vault through a cloud connection, and cloud connections are not built yet"
	for _, tc := range []struct {
		in   map[string]string
		want string // "" for no error
	}{
		{map[string]string{}, ""},
		{map[string]string{"command": "install", "version": "1.3"}, ""},
		{map[string]string{"command": "install", "isCustomVersion": "true", "url": "https://x/n.tar.gz", "checksum": "ab"}, ""},
		{map[string]string{"command": "install", "isCustomVersion": "true"},
			"task 'ImageSign' needs input 'url' when command = install and isCustomVersion = true; task 'ImageSign' needs input 'checksum' when command = install and isCustomVersion = true"},
		{map[string]string{"command": "verify", "artifactRefs": "r@sha256:1", "trustPolicy": "p.json", "trustStore": "ts", "allowReferrersAPI": "true"}, ""},
		{map[string]string{"command": "verify", "trustPolicy": "p.json", "trustStore": "ts"},
			"task 'ImageSign' needs input 'artifactRefs' when command = sign or verify"},
		{map[string]string{"command": "sign", "artifactRefs": "r@sha256:1", "keyid": "k"},
			"input 'plugin' of task 'ImageSign@1' defaults to 'cloudKeyVault', which is not supported here: " + plugin},
		{map[string]string{"command": "sign", "artifactRefs": "r@sha256:1", "keyid": "k", "plugin": "cloudKeyVault"},
			"value 'cloudKeyVault' of input 'plugin' is not supported: " + plugin},
		{map[string]string{"command": "verify", "artifactRefs": "r@sha256:1", "trustPolicy": "p.json", "trustStore": "ts", "kvServiceConection": "c"},
			"input 'kvServiceConection' of task 'ImageSign@1' is not supported: cloud connections are not built yet"},
	} {
		if got := check(tc.in); got != tc.want {
			t.Errorf("%v:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}
