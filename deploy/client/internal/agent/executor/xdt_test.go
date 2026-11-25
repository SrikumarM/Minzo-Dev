// SPDX-License-Identifier: Apache-2.0

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const xdtDecl = `xmlns:xdt="http://schemas.microsoft.com/XML-Document-Transform"`

// transformText applies the transform text xf to the document text doc.
func transformText(t *testing.T, doc, xf string) (string, []string, error) {
	t.Helper()
	d, err := parseXML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	x, err := parseXML([]byte(xf))
	if err != nil {
		t.Fatal(err)
	}
	warnings, err := applyXDT(d, x)
	return string(d.bytes()), warnings, err
}

// TestXDTOperations covers R10 and KTD4: every Transform and Locator of the task page on a
// web.config, compared with a hand-written expected file.
func TestXDTOperations(t *testing.T) {
	read := func(name string) string { return readFile(t, filepath.Join("testdata", "xdt", name)) }
	got, warnings, err := transformText(t, read("web.config"), read("web.Release.config"))
	if err != nil {
		t.Fatal(err)
	}
	if want := read("web.expected.config"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings %q", warnings)
	}
}

// TestXMLRoundTrip covers KTD4: a document the task does not change is written back byte for
// byte, comments, processing instructions, entities and spacing included.
func TestXMLRoundTrip(t *testing.T) {
	doc := "<?xml version=\"1.0\"?>\r\n<!-- c -->\r\n<a  x = 'it&apos;s' >\r\n  <?pi data?>\r\n  <b/><c></c>&amp; text<![CDATA[<raw>]]>\r\n</a >\r\n"
	d, err := parseXML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(d.bytes()); got != doc {
		t.Fatalf("%q", got)
	}
}

// TestXDTWarnsAndRefuses covers KTD4 and AE9: a Replace with no match is a warning, and
// xdt:Import, an unknown xdt attribute and XPath outside the subset fail naming the construct.
func TestXDTWarnsAndRefuses(t *testing.T) {
	doc := "<configuration><appSettings><add key=\"a\" value=\"1\"/></appSettings></configuration>"
	_, warnings, err := transformText(t, doc, `<configuration `+xdtDecl+`><appSettings><add key="zz" xdt:Transform="Replace" xdt:Locator="Match(key)"/></appSettings></configuration>`)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "Replace") || !strings.Contains(warnings[0], "found no element") {
		t.Fatalf("warnings %q: %v", warnings, err)
	}
	for _, c := range []struct{ xf, want string }{
		{`<configuration ` + xdtDecl + `><xdt:Import path="evil.dll" namespace="Evil"/></configuration>`, "'xdt:Import'"},
		{`<configuration ` + xdtDecl + `><appSettings xdt:Transform="Remove" xdt:Locator="XPath(/configuration/appSettings/following-sibling::x)"/></configuration>`, "'following-sibling::x'"},
		{`<configuration ` + xdtDecl + `><appSettings xdt:Transform="Remove" xdt:Locator="XPath(//add)"/></configuration>`, "'//'"},
		{`<configuration ` + xdtDecl + `><appSettings><add xdt:Transform="Remove" xdt:Locator="Condition(contains(@key,'a'))"/></appSettings></configuration>`, "contains(@key,'a')"},
		{`<configuration ` + xdtDecl + `><appSettings xdt:Transform="XSLT(x.xsl)"/></configuration>`, "'XSLT'"},
		{`<configuration ` + xdtDecl + `><appSettings xdt:SupressWarnings="true"/></configuration>`, "'xdt:SupressWarnings'"},
	} {
		_, _, err := transformText(t, doc, c.xf)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %s", c.xf, err, c.want)
		}
	}
}

// TestXDTDocumentRootDoesNotPanic covers F5: a transform that targets the parentless document
// node must fail with a task error, not nil-dereference and panic the whole agent.
func TestXDTDocumentRootDoesNotPanic(t *testing.T) {
	doc := "<configuration/>"
	for _, xf := range []string{
		`<configuration ` + xdtDecl + ` xdt:Transform="Remove" xdt:Locator="XPath(/.)"/>`,
		`<configuration ` + xdtDecl + ` xdt:Transform="RemoveAll" xdt:Locator="XPath(/.)"/>`,
		`<configuration ` + xdtDecl + ` xdt:Transform="Replace" xdt:Locator="XPath(/.)"/>`,
	} {
		_, _, err := transformText(t, doc, xf)
		if err == nil || !strings.Contains(err.Error(), "document root") {
			t.Errorf("%s: %v, want a document-root error", xf, err)
		}
	}
}

// TestXPathSubset covers the predicates of the subset: [@a], and binding tighter than or, a
// position, and the . and .. steps.
func TestXPathSubset(t *testing.T) {
	d, err := parseXML([]byte(`<r><i a="1" b="x"/><i a="2"/><i b="y"/><j/></r>`))
	if err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]int{
		"/r/i[@b]":                          2,
		"/r/i[@a='2' or @a='1' and @b='x']": 2,
		"/r/i[@a='1' and @b='y' or @a='2']": 1,
		"/r/i[3]":                           1,
		"/r/*":                              4,
		"/r/i/../j/.":                       1,
		"/r/i[@a][2]":                       1,
	} {
		steps, err := parseXPath(expr)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(selectPath(d, steps)); got != want {
			t.Errorf("%s selects %d, want %d", expr, got, want)
		}
	}
}

// TestSubstituteXML covers R7: appSettings, connectionStrings, applicationSettings and
// parameters.xml keys take the variable of their name, and no key is added.
func TestSubstituteXML(t *testing.T) {
	vars := map[string]string{"environment": "Prod & <live>", "main": "Server=prod", "mysetting": "42", "parama": "pv", "absent": "x"}
	cfg := `<configuration>
  <appSettings><add key="Environment" value="dev"/><add key="Other" value="o"/></appSettings>
  <connectionStrings><add name="Main" connectionString="Server=dev"/></connectionStrings>
  <applicationSettings><App.Properties.Settings><setting name="MySetting" serializeAs="String"><value>1</value></setting></App.Properties.Settings></applicationSettings>
</configuration>`
	want := `<configuration>
  <appSettings><add key="Environment" value="Prod &amp; &lt;live&gt;"/><add key="Other" value="o"/></appSettings>
  <connectionStrings><add name="Main" connectionString="Server=prod"/></connectionStrings>
  <applicationSettings><App.Properties.Settings><setting name="MySetting" serializeAs="String"><value>42</value></setting></App.Properties.Settings></applicationSettings>
</configuration>`
	got, done, err := substituteXMLFile([]byte(cfg), vars, false)
	if err != nil || string(got) != want || strings.Join(done, ",") != "Environment,Main,MySetting" {
		t.Fatalf("%s\n%q: %v", got, done, err)
	}
	params := `<parameters><parameter name="ParamA" defaultValue="a"/></parameters>`
	if got, _, _ := substituteXMLFile([]byte(params), vars, false); string(got) != params {
		t.Fatalf("a parameters element outside parameters.xml changed: %s", got)
	}
	if got, _, _ := substituteXMLFile([]byte(params), vars, true); string(got) != `<parameters><parameter name="ParamA" defaultValue="pv"/></parameters>` {
		t.Fatalf("parameters.xml: %s", got)
	}
}

// TestXDTFileForm covers KTD4: a CRLF file with a byte order mark keeps both.
func TestXDTFileForm(t *testing.T) {
	dir := t.TempDir()
	cfg, xf := filepath.Join(dir, "web.config"), filepath.Join(dir, "web.Release.config")
	writeBytes(t, cfg, []byte("\ufeff<configuration>\r\n  <a/>\r\n</configuration>\r\n"))
	writeBytes(t, xf, []byte(`<configuration `+xdtDecl+">\n  <b xdt:Transform=\"Insert\"/>\n</configuration>\n"))
	got, err := xdtFile(nil, cfg, xf)
	if err != nil {
		t.Fatal(err)
	}
	if want := "\ufeff<configuration>\r\n  <a/>\r\n  <b/>\r\n</configuration>\r\n"; string(got) != want {
		t.Fatalf("%q", got)
	}
	if _, err := os.Stat(cfg); err != nil {
		t.Fatal(err)
	}
}
