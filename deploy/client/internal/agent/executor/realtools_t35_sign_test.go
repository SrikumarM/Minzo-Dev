// SPDX-License-Identifier: Apache-2.0

//go:build realtools

package executor

// Real-tool run of ImageSign@1: install downloads notation 1.3.2 with its published checksums,
// a script signs an artifact pushed with oras to a registry:2 on localhost:5000 (the test
// container shares the registry's network, so notation talks plain HTTP to it), and verify runs
// against a trust policy and trust store laid out in the repository.
//   T35_REG  set to localhost:5000 when the registry is there

import (
	"path/filepath"
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

const t35Policy = `{"version":"1.0","trustPolicies":[{"name":"rt","registryScopes":["*"],` +
	`"signatureVerification":{"level":"strict"},"trustStores":["ca:rt35"],"trustedIdentities":["*"]}]}`

func TestRealT35ImageSign(t *testing.T) {
	reg := envOrSkip(t, "T35_REG")
	need(t, "oras")
	newFakeTask(t)
	work := t.TempDir()
	writeTree(t, filepath.Join(work, "12", "s"), map[string]string{"trust/policy.json": t35Policy, "a.txt": "signed", "b.txt": "unsigned"})
	home, other := filepath.Join(work, "signhome"), filepath.Join(work, "otherhome")
	signed, unsigned := reg+"/demo:v1", reg+"/demo:unsigned"
	sign := `set -e; cd "$BUILD_SOURCESDIRECTORY"
oras push --plain-http ` + signed + ` a.txt
oras push --plain-http ` + unsigned + ` b.txt
notation version
notation cert generate-test --default rt35
notation sign ` + signed + `
notation ls ` + signed + `
cp -r "$XDG_CONFIG_HOME/notation/truststore/x509" trust/
find trust
XDG_CONFIG_HOME=` + other + ` notation cert generate-test rt35
mkdir -p trust2 && cp -r ` + other + `/notation/truststore/x509 trust2/
# Which policy file name does notation read? Only one of the two in each configuration.
for n in trustpolicy.json trustpolicy.oci.json; do
  d=$(mktemp -d); mkdir -p $d/notation; cp trust/policy.json $d/notation/$n; mkdir -p $d/notation/truststore; cp -r trust/x509 $d/notation/truststore/
  echo "== only $n"; XDG_CONFIG_HOME=$d notation policy show || true; XDG_CONFIG_HOME=$d notation verify ` + signed + ` && echo "verify-with-$n=ok" || echo "verify-with-$n=failed"
done`
	verify := func(ref, store string, extra ...string) map[string]any {
		in := map[string]string{"command": "verify", "artifactRefs": ref, "trustPolicy": "trust/policy.json", "trustStore": store}
		for i := 0; i+1 < len(extra); i += 2 {
			in[extra[i]] = extra[i+1]
		}
		return step("ImageSign", in, "condition", "always()")
	}
	f := &fakeReports{}
	dumpOnFail(t, f, 7)
	runInWork(t, f, work, t3conns(fakeMessage(
		step("ImageSign", map[string]string{}),
		fakeStep(map[string]string{"sh": sign}, "env", map[string]string{"XDG_CONFIG_HOME": home}),
		verify(signed, "trust"),
		verify(unsigned, "trust"),
		verify(signed, "trust2"),
		verify(signed+","+unsigned, "trust"),
		verify(signed, "trust", "allowReferrersAPI", "true"),
	), map[string]protocol.Connection{}))
	for seq := 1; seq <= 7; seq++ {
		t.Logf("---- step %d: %s %q", seq, f.record(seq).Result, issueTexts(f.record(seq).Issues))
		for _, l := range f.stepLines(t, seq) {
			t.Log(l)
		}
	}
	wantResults(t, f, protocol.Succeeded, protocol.Succeeded, protocol.Succeeded, protocol.Failed, protocol.Failed, protocol.Failed, protocol.Succeeded)
	if !hasLine(t, f, 1, "The download matches its published sha256") {
		t.Errorf("install did not check the published checksum")
	}
}
