// SPDX-License-Identifier: Apache-2.0

package checksum

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// abc holds the published test vectors for the input "abc".
var abc = map[string]string{
	"md5":    "900150983cd24fb0d6963f7d28e17f72",
	"sha1":   "a9993e364706816aba3e25717850c26c9cd0d89d",
	"sha224": "23097d223405d8228642a477bda255b32aadbce4bda0b3f7e36c9da7",
	"sha256": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	"sha384": "cb00753f45a35e8bb5a03d699ac65007272c32ab0eded1631a8b605a43ff5bed8086072ba1e7cc2358baeca134c825a7",
	"sha512": "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f",
}

const s256 = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestSumAndVerify(t *testing.T) {
	if len(abc) != len(Algos) {
		t.Fatalf("vectors for %d algorithms, Algos has %d", len(abc), len(Algos))
	}
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, a := range Algos {
		got, err := Sum(a, strings.NewReader("abc"))
		if err != nil || got != abc[a] {
			t.Errorf("Sum(%s) = %s, %v", a, got, err)
		}
		if err := Verify(f, Checksum{a, strings.ToUpper(abc[a])}); err != nil {
			t.Errorf("Verify(%s) upper case: %v", a, err)
		}
	}
	if err := Verify(f, Checksum{"sha256", strings.Repeat("0", 64)}); err == nil || !strings.Contains(err.Error(), "is "+s256+", but 000") {
		t.Errorf("Verify mismatch: %v", err)
	}
	if err := Verify(filepath.Join(t.TempDir(), "nope"), Checksum{"md5", abc["md5"]}); err == nil || !strings.Contains(err.Error(), "open ") {
		t.Errorf("Verify missing file: %v", err)
	}
	if _, err := Sum("md4", strings.NewReader("")); err == nil || !strings.Contains(err.Error(), `"md4"; use md5, sha1, sha224, sha256, sha384, sha512`) {
		t.Errorf("Sum md4: %v", err)
	}
	if err := Verify(f, Checksum{"crc32", "00"}); err == nil || !strings.Contains(err.Error(), "unknown checksum algorithm") {
		t.Errorf("Verify crc32: %v", err)
	}
}

func TestParse(t *testing.T) {
	list := []byte("# made by sha256sum\n" + strings.ToUpper(s256) + "  pkg.tar.gz\n" + strings.Repeat("1", 64) + " *other\n")
	fetch := func(url string) ([]byte, error) {
		if url == "https://h/fail" {
			return nil, errors.New("404 not found")
		}
		return list, nil
	}
	ok := []struct {
		name, value, algo, file string
		want                    Checksum
	}{
		{"prefixed", "sha256:" + s256, "", "", Checksum{"sha256", s256}},
		{"upper algo and hex, spaces", "  SHA256 : " + strings.ToUpper(s256) + " \n", "", "", Checksum{"sha256", s256}},
		{"prefix wins over algo", "md5:" + abc["md5"], "sha1", "", Checksum{"md5", abc["md5"]}},
		{"bare hex", abc["sha1"], "sha1", "", Checksum{"sha1", abc["sha1"]}},
		{"bare hex upper algo", abc["sha512"], "SHA512", "", Checksum{"sha512", abc["sha512"]}},
		{"prefixed url", "sha256:https://h/SHA256SUMS", "", "pkg.tar.gz", Checksum{"sha256", s256}},
		{"bare url with algo", "https://h/SHA256SUMS", "sha256", "other", Checksum{"sha256", strings.Repeat("1", 64)}},
		{"file url", "sha256:file:///x/sums", "", "pkg.tar.gz", Checksum{"sha256", s256}},
	}
	for _, c := range ok {
		got, err := Parse(c.value, c.algo, c.file, fetch)
		if err != nil || got != c.want {
			t.Errorf("%s: Parse = %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
	bad := []struct {
		name, value, algo, want string
		fetch                   func(string) ([]byte, error)
	}{
		{"empty", "  ", "sha256", "is empty", fetch},
		{"no algo", s256, "", "no algorithm", fetch},
		{"empty prefix", ":" + s256, "", "no algorithm", fetch},
		{"unknown algo", "md4:" + abc["md5"], "", `unknown checksum algorithm "md4"`, fetch},
		{"unknown separate algo", abc["md5"], "crc", `unknown checksum algorithm "crc"`, fetch},
		{"too short", "sha256:" + abc["sha1"], "", "the sha256 checksum must be 64 hex characters, this one is 40", fetch},
		{"too long", "md5:" + s256, "", "the md5 checksum must be 32 hex characters, this one is 64", fetch},
		{"empty value", "sha1:", "", "this one is 0", fetch},
		{"not hex", "md5:" + strings.Repeat("g", 32), "", "not 0-9 or a-f", fetch},
		{"inner space", "md5:" + strings.Repeat("a", 15) + " " + strings.Repeat("a", 16), "", "not 0-9 or a-f", fetch},
		{"url without fetch", "sha256:https://h/s", "", "not supported here", nil},
		{"fetch fails", "sha256:https://h/fail", "", "fetch the sha256 checksum file: 404 not found", fetch},
		{"name not in list", "sha256:https://h/s", "", `no sha256 line for "missing"`, fetch},
	}
	for _, c := range bad {
		_, err := Parse(c.value, c.algo, "missing", c.fetch)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Parse(%q, %q) error %v, want %q", c.name, c.value, c.algo, err, c.want)
		}
	}
}

func TestParseList(t *testing.T) {
	a, b := s256, strings.Repeat("b", 64)
	ok := []struct{ name, data, algo, file, want string }{
		{"gnu two spaces", a + "  app.zip\n", "sha256", "app.zip", a},
		{"gnu binary star", b + " *x\n" + a + " *app.zip\n", "sha256", "app.zip", a},
		{"single space", a + " app.zip", "sha256", "app.zip", a},
		{"tab", a + "\tapp.zip", "sha256", "app.zip", a},
		{"crlf and blank lines", "\r\n" + b + "  x\r\n" + a + "  app.zip\r\n\r\n", "sha256", "app.zip", a},
		{"name with spaces", a + "  my app.zip\n", "sha256", "my app.zip", a},
		{"dot slash", a + "  ./app.zip\n", "sha256", "app.zip", a},
		{"sub dir", a + "  dist/app.zip\n", "sha256", "app.zip", a},
		{"windows sub dir", a + " *dist\\app.zip\n", "sha256", "app.zip", a},
		{"exact beats base", b + "  dist/app.zip\n" + a + "  app.zip\n", "sha256", "app.zip", a},
		{"bsd", "SHA256 (app.zip) = " + a + "\n", "sha256", "app.zip", a},
		{"bsd picks its algo", "SHA512 (app.zip) = " + abc["sha512"] + "\nSHA256 (app.zip) = " + a, "sha256", "app.zip", a},
		{"bsd parens in name", "SHA256 (app (1).zip) = " + a, "sha256", "app (1).zip", a},
		{"openssl spelling", "SHA2-256(app.zip)= " + a, "sha256", "app.zip", a},
		{"bsd lower md5", "md5 (app.zip) = " + abc["md5"], "md5", "app.zip", abc["md5"]},
		{"sha-384 tag", "SHA-384 (app.zip) = " + abc["sha384"], "sha384", "app.zip", abc["sha384"]},
		{"only a hex", a + "\n", "sha256", "app.zip", a},
		{"stdin dash", a + "  -\n", "sha256", "app.zip", a},
		{"only a hex upper", strings.ToUpper(a), "sha256", "app.zip", a},
		{"no name asked, one line", a + "  other.zip\n", "sha256", "", a},
		{"same value twice", a + "  app.zip\n" + strings.ToUpper(a) + "  ./app.zip\n", "sha256", "app.zip", a},
		{"gnu lines of two algos", abc["sha1"] + "  app.zip\n" + a + "  app.zip\n", "sha256", "app.zip", a},
		{"escaped gnu line", "\\" + a + "  app.zip\n", "sha256", "app.zip", a},
	}
	for _, c := range ok {
		got, err := ParseList([]byte(c.data), c.algo, c.file)
		if err != nil || got != c.want {
			t.Errorf("%s: ParseList = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	bad := []struct{ name, data, algo, file, want string }{
		{"empty file", "", "sha256", "app.zip", `no sha256 line for "app.zip"`},
		{"only comments", "# nothing\n", "sha256", "app.zip", "no sha256 line"},
		{"other name", a + "  other.zip\n", "sha256", "app.zip", `no sha256 line for "app.zip"`},
		{"bsd other algo", "SHA512 (app.zip) = " + abc["sha512"], "sha256", "app.zip", "no sha256 line"},
		{"wrong length", abc["sha1"] + "  app.zip\n", "sha256", "app.zip", `line for "app.zip": the sha256 checksum must be 64 hex characters, this one is 40`},
		{"not hex", strings.Repeat("z", 64) + "  app.zip\n", "sha256", "app.zip", "not 0-9 or a-f"},
		{"two values", a + "  app.zip\n" + b + "  app.zip\n", "sha256", "app.zip", `different sha256 values for "app.zip"`},
		{"two base values", a + "  x/app.zip\n" + b + "  y/app.zip\n", "sha256", "app.zip", "different sha256 values"},
		{"unknown algo", a + "  app.zip\n", "sha3", "app.zip", "unknown checksum algorithm"},
		{"two lines no name", a + "  x\n" + b + "  y\n", "sha256", "", `no sha256 line for ""`},
	}
	for _, c := range bad {
		_, err := ParseList([]byte(c.data), c.algo, c.file)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ParseList error %v, want %q", c.name, err, c.want)
		}
	}
}

// checkResult is the property every successful parse keeps: a known algo and a lowercase hex of its length.
func checkResult(t *testing.T, algo, h string) {
	hh, err := New(algo)
	if err != nil {
		t.Fatalf("result algo %q: %v", algo, err)
	}
	if len(h) != hh.Size()*2 || strings.ToLower(h) != h || checkHex(algo, h) != nil {
		t.Fatalf("result %s:%q is not valid lowercase hex", algo, h)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("sha256:"+s256, "", "a", "")
	f.Add(abc["md5"], "MD5", "", "")
	f.Add("sha1:https://h/s", "", "app.zip", abc["sha1"]+"  app.zip\n")
	f.Add("https://h/s", "sha512", "app.zip", "SHA512 (app.zip) = "+abc["sha512"])
	f.Add("md4:x", "", "", "")
	f.Add(":", ":", ":", ":")
	f.Add("sha256::://", "sha1", "\x00", "\\\n*\r\n")
	f.Fuzz(func(t *testing.T, value, algo, name, body string) {
		fetch := func(string) ([]byte, error) { return []byte(body), nil }
		c, err := Parse(value, algo, name, fetch)
		if err == nil {
			checkResult(t, c.Algo, c.Hex)
		}
	})
}

func FuzzParseList(f *testing.F) {
	f.Add(s256+"  app.zip\n", "sha256", "app.zip")
	f.Add(abc["md5"]+" *./app.zip\r\n", "md5", "app.zip")
	f.Add("SHA2-256(app (1).zip)= "+s256, "sha256", "app (1).zip")
	f.Add("#\n\n\\"+abc["sha1"]+"\tx", "sha1", "")
	f.Add("( ) = ", "sha224", ")")
	f.Add(abc["sha224"]+"  -\n", "sha224", "x.iso")
	f.Add("SHA512 () = \nSHA512 (x)", "sha512", "x")
	f.Fuzz(func(t *testing.T, data, algo, name string) {
		h, err := ParseList([]byte(data), algo, name)
		if err == nil {
			checkResult(t, algo, h)
		}
	})
}
