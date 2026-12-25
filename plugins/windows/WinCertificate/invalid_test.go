// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
)

// sandbox makes a folder of good and bad certificate files and a fake that knows its pfx files.
// The fake's store already holds nothing, so every valid case would change something.
func sandbox(t testing.TB) (string, func() *fakeSys) {
	dir := t.TempDir()
	cerData, _ := os.ReadFile(fixturePEM(t))
	b, _ := pem.Decode(cerData)
	write(t, dir, "test.cer", b.Bytes)
	write(t, dir, "test.pem", cerData)
	write(t, dir, "two.pem", append(append([]byte{}, cerData...), cerData...))
	write(t, dir, "nocert.pem", []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"))
	write(t, dir, "junk.cer", []byte("this is not a certificate"))
	write(t, dir, "empty.cer", nil)
	write(t, dir, "big.cer", make([]byte, maxFile+1))
	os.Mkdir(filepath.Join(dir, "folder.cer"), 0o700)
	ca, caKey := makeCert(t, "Minzo CA", true, time.Now().Add(time.Hour), nil, nil)
	leaf, _ := makeCert(t, "minzo.test", false, time.Now().Add(time.Hour), ca, caKey)
	other, _ := makeCert(t, "other", false, time.Now().Add(time.Hour), nil, nil)
	pfx := map[string][]pfxCert{"site": {{ca.Raw, false}, {leaf.Raw, true}}, "twokeys": {{leaf.Raw, true}, {other.Raw, true}},
		"none": nil, "unclear": {{leaf.Raw, false}, {other.Raw, false}}, "bad": {{[]byte("junk"), true}}}
	for name := range pfx {
		write(t, dir, name+".pfx", []byte("pfx-"+name))
	}
	write(t, dir, "notpfx.p12", []byte("not a pfx"))
	return dir, func() *fakeSys {
		f := newFake()
		f.pfxPassword = "pw"
		for name, certs := range pfx {
			f.pfx["pfx-"+name] = certs
		}
		return f
	}
}

func TestInvalidInputs(t *testing.T) {
	dir, fake := sandbox(t)
	p := func(name string) string { return filepath.Join(dir, name) }
	cer, pfx := p("test.cer"), p("site.pfx")
	with := func(kv ...string) map[string]string {
		m := map[string]string{"path": cer}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	absent := func(kv ...string) map[string]string {
		m := map[string]string{"state": "absent"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	good := strings.ToLower(fixtureThumb)
	cases := []checktest.Case{
		{"nothing given", map[string]string{}, "the input path is required"},
		{"storeType unknown", with("storeType", "file"), "the input storeType"},
		{"service without a name", with("storeType", "service"), "the input serviceName"},
		{"service name with a backslash", with("storeType", "service", "serviceName", `W3SVC\My`), "the input serviceName"},
		{"service name with a dash", with("storeType", "service", "serviceName", "-x"), "the input serviceName"},
		{"service name with a new line", with("storeType", "service", "serviceName", "a\nb"), "the input serviceName"},
		{"service name too long", with("storeType", "service", "serviceName", strings.Repeat("s", 257)), "the input serviceName"},
		{"service with CurrentUser", with("storeType", "service", "serviceName", "W3SVC", "storeLocation", "CurrentUser"), "the input storeLocation"},
		{"service name without service", with("serviceName", "W3SVC"), "the input serviceName"},
		{"keyStorage unknown", with("keyStorage", "tpm"), "the input keyStorage"},
		{"keyStorage with a cer", with("keyStorage", "machine"), "the input keyStorage"},
		{"keyStorage with absent", map[string]string{"path": pfx, "password": "pw", "state": "absent", "keyStorage": "user"}, "the input keyStorage"},
		{"fileType unknown", with("fileType", "p7b"), "the input fileType"},
		{"fileType without a path", map[string]string{"thumbprint": fixtureThumb, "state": "absent", "fileType": "der"}, "the input fileType"},
		{"fileType der on a pem", with("path", p("test.pem"), "fileType", "der"), "not a DER file"},
		{"fileType pkcs12 on a cer", with("fileType", "pkcs12"), "pfx"},
		{"path empty", with("path", ""), "the input path is required"},
		{"path spaces", with("path", "   "), "the input path is required"},
		{"path newline only", with("path", "\n"), "the input path is required"},
		{"path tabs only", with("path", "\t\t"), "the input path is required"},
		{"present with only a thumbprint", with("path", "", "thumbprint", good), "the input path is required"},
		{"absent with nothing", absent(), "needs the input thumbprint or path"},
		{"absent with spaces", absent("thumbprint", "  ", "path", " "), "needs the input thumbprint or path"},
		{"path relative", with("path", "test.cer"), "the input path"},
		{"path dot relative", with("path", "./test.cer"), "the input path"},
		{"path dot dot", with("path", ".."), "the input path"},
		{"path dot dot inside", with("path", dir+string(filepath.Separator)+".."+string(filepath.Separator)+"test.cer"), "the input path"},
		{"path root", with("path", string(filepath.Separator)), "the input path"},
		{"path drive root", with("path", `C:\`), "the input path"},
		{"path tilde", with("path", "~/test.cer"), "the input path"},
		{"path starting with a dash", with("path", "-test.cer"), "the input path"},
		{"path with a new line", with("path", cer+"\n"+pfx), "the input path"},
		{"path with an escape", with("path", p("a\x1b[31m.cer")), "the input path"},
		{"path a folder", with("path", p("folder.cer")), "the input path"},
		{"path missing file", with("path", p("nope.cer")), "the input path"},
		{"path wrong extension", with("path", p("test.txt")), "the input path"},
		{"path no extension", with("path", p("test")), "the input path"},
		{"path key file", with("path", p("site.key")), "the input path"},
		{"path empty file", with("path", p("empty.cer")), "the input path"},
		{"path too big", with("path", p("big.cer")), "the input path"},
		{"path not a certificate", with("path", p("junk.cer")), "the input path"},
		{"path two PEM certificates", with("path", p("two.pem")), "the input path"},
		{"path PEM without a certificate", with("path", p("nocert.pem")), "the input path"},
		{"path a .p12 that is not a pfx", with("path", p("notpfx.p12"), "password", "pw"), "the input path"},
		{"pfx holding nothing", with("path", p("none.pfx"), "password", "pw"), "the input path"},
		{"pfx with two keys", with("path", p("twokeys.pfx"), "password", "pw"), "the input path"},
		{"pfx with no clear leaf", with("path", p("unclear.pfx"), "password", "pw"), "the input path"},
		{"pfx with a bad certificate", with("path", p("bad.pfx"), "password", "pw"), "the input path"},
		{"pfx wrong password", with("path", pfx, "password", "nope"), "the input password"},
		{"pfx no password", with("path", pfx), "the input password"},
		{"password with a cer", with("password", "pw"), "the input password"},
		{"password with absent and a thumbprint", absent("thumbprint", good, "password", "pw"), "the input password"},
		{"thumbprint too short", with("thumbprint", good[:39]), "the input thumbprint"},
		{"thumbprint too long", with("thumbprint", good+"0"), "the input thumbprint"},
		{"thumbprint sha256", absent("thumbprint", strings.Repeat("ab", 32)), "the input thumbprint"},
		{"thumbprint not hex", absent("thumbprint", strings.Repeat("zz", 20)), "the input thumbprint"},
		{"thumbprint 0x", absent("thumbprint", "0x"+good[2:]), "the input thumbprint"},
		{"thumbprint with a dash", absent("thumbprint", "-"+good[1:]), "the input thumbprint"},
		{"thumbprint with a new line", absent("thumbprint", good[:20]+"\n"+good[20:]), "the input thumbprint"},
		{"thumbprint with a tab", absent("thumbprint", good[:20]+"\t"+good[20:]), "the input thumbprint"},
		{"thumbprint word", absent("thumbprint", "abc"), "the input thumbprint"},
		{"thumbprint wildcard", absent("thumbprint", "*"), "the input thumbprint"},
		{"thumbprint other certificate", with("thumbprint", strings.Repeat("ab", 20)), "the input thumbprint"},
		{"thumbprint other certificate, absent", absent("path", cer, "thumbprint", strings.Repeat("ab", 20)), "the input thumbprint"},
		{"storeLocation unknown", with("storeLocation", "LocalSystem"), "the input storeLocation"},
		{"storeLocation path", with("storeLocation", `LocalMachine\My`), "the input storeLocation"},
		{"storeName unknown", with("storeName", "Personal"), "the input storeName"},
		{"storeName Disallowed", with("storeName", "Disallowed"), "the input storeName"},
		{"storeName path", with("storeName", `My\..\Root`), "the input storeName"},
		{"state unknown", with("state", "installed"), "the input state"},
		{"state true", with("state", "true"), "the input state"},
		{"keyExportable yes", with("path", pfx, "password", "pw", "keyExportable", "yes"), "the input keyExportable"},
		{"keyExportable 1", with("path", pfx, "password", "pw", "keyExportable", "1"), "the input keyExportable"},
		{"keyExportable with a cer", with("keyExportable", "true"), "the input keyExportable"},
		{"keyExportable with absent", absent("path", pfx, "password", "pw", "keyExportable", "true"), "the input keyExportable"},
	}
	for _, v := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)", "x'y", "a&b", "a|b") {
		cases = append(cases,
			checktest.Case{"path " + v, with("path", v), "the input path"},
			checktest.Case{"path in dir " + v, with("path", p(v+".cer")), "the input path"},
			checktest.Case{"thumbprint " + v, absent("thumbprint", v), "the input thumbprint"},
			checktest.Case{"storeLocation " + v, with("storeLocation", v), "the input storeLocation"},
			checktest.Case{"storeName " + v, with("storeName", "My"+v), "the input storeName"},
			checktest.Case{"state " + v, with("state", v), "the input state"},
			checktest.Case{"keyExportable " + v, with("keyExportable", v), "the input keyExportable"},
			checktest.Case{"password " + v + " with a cer", with("password", v), "the input password"},
			checktest.Case{"password " + v + " wrong for the pfx", with("path", pfx, "password", v), "the input password"},
		)
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := fake()
		err := run(r, f)
		if f.violation {
			t.Error("a store opened read-only was changed")
		}
		for _, o := range f.opens {
			if strings.HasSuffix(o, " write") {
				t.Errorf("opened %s for a bad input", o)
			}
		}
		return f.calls, err
	})
}

// A password never shows in an error or the log, other than in the setsecret line that masks it.
func TestPasswordNeverLogged(t *testing.T) {
	dir, fake := sandbox(t)
	const secret = "Sup3r-S3cret!"
	for _, in := range []map[string]string{
		{"path": filepath.Join(dir, "site.pfx"), "password": secret},
		{"path": filepath.Join(dir, "test.cer"), "password": secret},
		{"path": filepath.Join(dir, "notpfx.p12"), "password": secret},
		{"path": filepath.Join(dir, "site.pfx"), "password": secret, "state": "bogus"},
	} {
		setInputs(t, in)
		var out strings.Builder
		task.Out = &out
		err := run(&task.Run{}, fake())
		task.Out = io.Discard
		log := out.String()
		if !strings.HasPrefix(log, "##mz[task.setsecret]"+secret+"\n") || strings.Count(log, secret) != 1 {
			t.Errorf("%v: log %q", in, log)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%v: error shows the password: %v", in, err)
		}
	}
}

// FuzzInputs: any inputs give success or an error, never a panic, a change on a read-only store, a
// change after an error, or an output after an error. {dir} is the sandbox; a path outside it is not
// read, so the fuzzer never reads the host.
func FuzzInputs(f *testing.F) {
	good := strings.ToLower(fixtureThumb)
	f.Add("{dir}/test.cer", "", "", "", "", "", "")
	f.Add("{dir}/test.pem", "", good, "CurrentUser", "Root", "false", "present")
	f.Add("{dir}/site.pfx", "pw", "", "LocalMachine", "WebHosting", "true", "present")
	f.Add("", "", good, "", "", "", "absent")
	f.Add("{dir}/site.pfx", "pw", "", "", "", "", "absent")
	f.Add("{dir}/site.pfx", "nope", "", "", "", "", "")
	f.Add("{dir}/twokeys.pfx", "pw", "", "", "", "", "")
	f.Add("{dir}/unclear.pfx", "pw", "", "", "", "", "")
	f.Add("{dir}/bad.pfx", "pw", "", "", "", "", "")
	f.Add("{dir}/none.pfx", "pw", "", "", "", "", "")
	f.Add("{dir}/junk.cer", "", "", "", "", "", "")
	f.Add("{dir}/two.pem", "", "", "", "", "", "")
	f.Add("{dir}/empty.cer", "", "", "", "", "", "")
	f.Add("{dir}/folder.cer", "", "", "", "", "", "")
	f.Add("{dir}/../test.cer", "", "", "", "", "", "")
	f.Add("test.cer", "", "", "", "", "", "")
	f.Add("", "", "", "", "", "", "")
	f.Add("\n", "\n", "\n", "\n", "\n", "\n", "\n")
	f.Add("{dir}/test.cer", "pw", strings.Repeat("ab", 20), "LocalSystem", "Personal", "yes", "installed")
	f.Add("-x", "-x", "-"+good[1:], "-x", "-x", "-x", "-x")
	for _, v := range append(checktest.Injections, "x;echo INJECTED", "$(echo INJECTED)") {
		f.Add(v, v, v, v, v, v, v)
		f.Add("{dir}/"+v+".cer", v, v, "", "", "", "")
	}
	dir, fake := sandbox(f)
	f.Fuzz(func(t *testing.T, path, password, thumbprint, location, name, exportable, state string) {
		path = strings.ReplaceAll(path, "{dir}", dir)
		in := map[string]string{"path": path, "password": password, "thumbprint": thumbprint, "storeLocation": location,
			"storeName": name, "keyExportable": exportable, "state": state}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				return // an environment variable cannot hold a NUL byte, so the agent cannot pass one
			}
		}
		setInputs(t, in)
		task.Out = io.Discard
		if o, err := readInputs(); err == nil && o.path != "" {
			if rel, err := filepath.Rel(dir, o.path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return
			}
		}
		var out strings.Builder
		task.Out = &out
		fs := fake()
		r := &task.Run{}
		err := run(r, fs)
		task.Out = io.Discard
		if fs.violation {
			t.Fatal("a store opened read-only was changed")
		}
		if err != nil && len(fs.calls) > 0 {
			t.Fatalf("a failed run changed something: %q", fs.calls)
		}
		if err != nil && strings.Contains(out.String(), "setvariable") {
			t.Fatalf("a failed run set outputs: %s", out.String())
		}
	})
}
