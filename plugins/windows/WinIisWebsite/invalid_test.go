// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"strings"
	"testing"

	"minzo.dev/plugins/internal/task"
	"minzo.dev/plugins/windows/internal/checktest"
	"minzo.dev/plugins/windows/internal/iis"
)

func TestInvalidInputs(t *testing.T) {
	s := func(k, v string) map[string]string { return map[string]string{"name": "MinzoTestSite", k: v} }
	b := func(v string) map[string]string { return s("bindings", v) }
	cases := []checktest.Case{
		{"name missing", map[string]string{}, "name is required"},
		{"name spaces", map[string]string{"name": "   "}, "name is required"},
		{"name newline only", map[string]string{"name": "\n"}, "name is required"},
		{"name with a new line", map[string]string{"name": "Mz\nSite"}, "the input name"},
		{"name starting with -", map[string]string{"name": "-MzSite"}, "the input name"},
		{"name with a slash", map[string]string{"name": "Mz/Site"}, "the input name"},
		{"name path", map[string]string{"name": `..\MzSite`}, "the input name"},
		{"name wildcard", map[string]string{"name": "Mz?"}, "the input name"},
		{"name too long", map[string]string{"name": strings.Repeat("a", 256)}, "the input name"},
		{"siteId word", s("siteId", "abc"), "the input siteId"},
		{"siteId zero", s("siteId", "0"), "the input siteId"},
		{"siteId negative", s("siteId", "-1"), "the input siteId"},
		{"siteId huge", s("siteId", "4294967296"), "the input siteId"},
		{"siteId fraction", s("siteId", "1.5"), "the input siteId"},
		{"state unknown", s("state", "present"), "the input state"},
		{"preloadEnabled yes", s("preloadEnabled", "yes"), "the input preloadEnabled"},
		{"physicalPath relative", s("physicalPath", `inetpub\mz`), "the input physicalPath"},
		{"physicalPath dot dot", s("physicalPath", `C:\inetpub\..\Windows`), "the input physicalPath"},
		{"physicalPath drive root", s("physicalPath", `C:\`), "the input physicalPath"},
		{"physicalPath drive only", s("physicalPath", `C:`), "the input physicalPath"},
		{"physicalPath share root", s("physicalPath", `\\server\share`), "the input physicalPath"},
		{"physicalPath device", s("physicalPath", `\\?\C:\x`), "the input physicalPath"},
		{"physicalPath rooted", s("physicalPath", `\inetpub\mz`), "the input physicalPath"},
		{"physicalPath reserved", s("physicalPath", `C:\a|b`), "the input physicalPath"},
		{"physicalPath new line", s("physicalPath", "C:\\a\nb"), "the input physicalPath"},
		{"physicalPath bad variable", s("physicalPath", `%1%\x`), "the input physicalPath"},
		{"applicationPool bad", s("applicationPool", "Mz;Pool"), "the input applicationPool"},
		{"applicationPool starting with -", s("applicationPool", "-x"), "the input applicationPool"},
		{"bindings a list", b("- port: 80"), "the input bindings"},
		{"bindings bad yaml", b("add: [{port: 80"), "the input bindings"},
		{"bindings unknown key", b("replace: []"), "the input bindings"},
		{"bindings set null", b("set:"), "gives set no list"},
		{"bindings set and add", b("set: [{port: 80}]\nadd: [{port: 81}]"), "give it alone"},
		{"bindings add twice by case", b("add: [{port: 80}]\nAdd: [{port: 81}]"), "the input bindings gives add twice"},
		{"bindings add not a list", b("add: {port: 80}"), "the input bindings"},
		{"bindings item not a mapping", b("add: [80]"), "the input bindings"},
		{"bindings unknown item key", b("add: [{port: 80, sslFlags: 1}]"), "the input bindings"},
		{"bindings protocol ftp", b("add: [{protocol: ftp, port: 21}]"), "the input bindings"},
		{"bindings port zero", b("add: [{port: 0}]"), "the input bindings"},
		{"bindings port huge", b("add: [{port: 65536}]"), "the input bindings"},
		{"bindings port word", b("add: [{port: http}]"), "the input bindings"},
		{"bindings port negative", b("add: [{port: -1}]"), "the input bindings"},
		{"bindings ip bad", b("add: [{ip: 10.0.0.256}]"), "the input bindings"},
		{"bindings ip network", b("add: [{ip: 10.0.0.0/8}]"), "the input bindings"},
		{"bindings hostname space", b("add: [{hostname: 'a b'}]"), "the input bindings"},
		{"bindings hostname colon", b("add: [{hostname: 'a:b'}]"), "the input bindings"},
		{"bindings hostname starting with -", b("add: [{hostname: -a.example.com}]"), "the input bindings"},
		{"bindings hostname new line", b("add: [{hostname: \"a\\nb\"}]"), "the input bindings"},
		{"bindings hash short", b("add: [{protocol: https, certificateHash: ABC}]"), "the input bindings"},
		{"bindings hash not hex", b("add: [{protocol: https, certificateHash: " + strings.Repeat("Z", 40) + "}]"), "the input bindings"},
		{"bindings hash on http", b("add: [{certificateHash: " + hashA + "}]"), "the input bindings"},
		{"bindings sni on http", b("add: [{hostname: a.example.com, useSni: true}]"), "the input bindings"},
		{"bindings sni without host", b("add: [{protocol: https, useSni: true}]"), "the input bindings"},
		{"bindings sni yes", b("add: [{protocol: https, hostname: a.example.com, useSni: yes}]"), "the input bindings"},
		{"bindings ccs with a hash", b("add: [{protocol: https, hostname: a.example.com, useCcs: true, certificateHash: " + hashA + "}]"), "the input bindings"},
		{"bindings store bad", b("add: [{protocol: https, certificateHash: " + hashA + ", certificateStoreName: 'My;x'}]"), "the input bindings"},
		{"bindings duplicate", b("add: [{port: 80}, {port: 80, ip: '*'}]"), "the input bindings lists the binding"},
		{"bindings remove with protocol", b("remove: [{port: 80, protocol: http}]"), "the input bindings"},
		{"bindings remove without port", b("remove: [{hostname: a.example.com}]"), "the input bindings"},
		{"bindings nested value", b("add: [{port: [80]}]"), "the input bindings"},
	}
	for _, p := range checktest.Injections {
		cases = append(cases, checktest.Case{Name: "physicalPath " + p, Inputs: s("physicalPath", p), Want: "the input physicalPath"},
			checktest.Case{Name: "hostname " + p, Inputs: b("add: [{hostname: '" + strings.ReplaceAll(p, "'", "''") + "'}]"), Want: "the input bindings"})
		if strings.ContainsAny(p, iis.BadNameChars) || strings.HasPrefix(p, "-") {
			cases = append(cases, checktest.Case{Name: "name " + p, Inputs: map[string]string{"name": p}, Want: "the input name"})
			cases = append(cases, checktest.Case{Name: "applicationPool " + p, Inputs: s("applicationPool", p), Want: "the input applicationPool"})
		}
	}
	checktest.Run(t, cases, func(r *task.Run) ([]string, error) {
		f := existing()
		err := run(r, f)
		return f.calls, err
	})
}

func FuzzInputs(f *testing.F) {
	f.Add("MinzoTestSite", "5", "started", `C:\inetpub\mzsite`, "MzPool", "add: [{port: 8080}]", "true")
	f.Add("MinzoTestSite", "", "absent", "", "", "", "")
	f.Add("MinzoTestSite", "", "stopped", "", "", "set: [{protocol: https, port: 8443, hostname: mz.example.com, certificateHash: "+hashA+", useSni: true}]", "")
	f.Add("x;echo INJECTED", "-1", "gone", `..\x`, "$(echo INJECTED)", "remove: [{port: 80, x: 1}]", "yes")
	f.Add("Mz Site", "99999999999999999999", "restarted", `\\?\C:\x`, "-x", "add: [{ip: '::1', port: 65536}]", "")
	f.Fuzz(func(t *testing.T, name, id, state, path, pool, bindings, preload string) {
		task.Out = io.Discard
		in := map[string]string{"name": name, "siteId": id, "state": state, "physicalPath": path, "applicationPool": pool, "bindings": bindings, "preloadEnabled": preload}
		for _, v := range in {
			if strings.ContainsRune(v, 0) {
				t.Skip("the environment cannot hold a NUL byte")
			}
		}
		setInputs(t, in)
		fk := existing()
		if len(name)%2 == 1 {
			fk = &fake{pools: map[string]bool{"mzpool": true}}
		}
		if err := run(&task.Run{}, fk); err != nil && len(fk.calls) > 0 {
			t.Fatalf("failed with %v after the changing calls %v", err, fk.calls)
		}
	})
}
