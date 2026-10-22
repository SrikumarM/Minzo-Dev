// SPDX-License-Identifier: Apache-2.0

package gitprovider

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// parseGenericGit reads a generic-git delivery, a push only (R17):
// {"repository", "ref", "before", "after"}, where repository is the path under the connection
// URL. A post-receive hook can send one per updated ref.
func parseGenericGit(h http.Header, body []byte) (Delivery, error) {
	d := Delivery{ID: h.Get("X-Delivery-Id")}
	var p struct {
		Repository string `json:"repository"`
		Ref        string `json:"ref"`
		Before     string `json:"before"`
		After      string `json:"after"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return d, fmt.Errorf("generic-git payload: %w", err)
	}
	d.Changes = refChange(p.Repository, p.Ref, p.Before, p.After)
	return d, nil
}
