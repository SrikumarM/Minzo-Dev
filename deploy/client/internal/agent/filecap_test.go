// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"testing"

	"github.com/batikair/pipelines/internal/protocol"
)

// The server warns on runs published by an agent without this capability, so every build reports it.
func TestCapabilitiesReportSingleFileArtifacts(t *testing.T) {
	if got := Capabilities("a1", nil)[protocol.CapabilityFileArtifacts]; got != "true" {
		t.Fatalf("capability %q", got)
	}
}
