// SPDX-License-Identifier: Apache-2.0

package textfile

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A file with its own protected DACL keeps it: the temporary file must not bring the folder's permissions.
func TestWriteKeepsDACL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret.config")
	os.WriteFile(p, []byte("a\r\n"), 0o644)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, _ := want.DACL()
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	// The temporary file has the protected DACL already while the content goes in.
	src := &peek{r: []byte("b\r\n"), at: func() {
		m, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".secret.config.*.tmp"))
		if len(m) != 1 {
			t.Errorf("temporary files %v", m)
			return
		}
		tmp, err := windows.GetNamedSecurityInfo(m[0], windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil || tmp.String() != before.String() {
			t.Errorf("while written the temporary file had %v, %v; want %s", tmp, err, before)
		}
	}}
	if err := WriteFrom(p, src); err != nil {
		t.Fatal(err)
	}
	after, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if before.String() != after.String() {
		t.Errorf("permissions before %s, after %s", before, after)
	}
}

// peek is a reader that calls at before its first read.
type peek struct {
	r  []byte
	at func()
}

func (p *peek) Read(b []byte) (int, error) {
	if p.at != nil {
		p.at()
		p.at = nil
	}
	if len(p.r) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.r)
	p.r = p.r[n:]
	return n, nil
}
