// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"os"
	"testing"

	"minzo.dev/minzo/internal/safedial"
)

// TestMain relaxes the SSRF dialer guard for this package's tests, whose fake git hosts, HttpRequest
// targets and object stores listen on loopback. Production keeps the guard; it is exercised on its
// own in internal/httptask.
func TestMain(m *testing.M) {
	safedial.SetForTest(true)
	os.Exit(m.Run())
}
