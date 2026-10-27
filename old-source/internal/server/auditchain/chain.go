// SPDX-License-Identifier: Apache-2.0

// Package auditchain seals the audit log into a SHA-256 hash chain and verifies it (plan
// R40-R46, ADR 0022, Audit hash chain). Only the leader runs the sealer; anyone with audit.verify
// can run Verify.
package auditchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"

	"github.com/batikair/pipelines/internal/server/store"
)

// atFormat is RFC 3339 in UTC with microseconds, the precision PostgreSQL stores (plan R41).
const atFormat = "2006-01-02T15:04:05.000000Z07:00"

// zero is the previous hash of sequence 1 (plan R40).
var zero = make([]byte, sha256.Size)

// Canonical returns the bytes a row's hash covers: compact JSON of its sequence, id, time, actor
// (null for none), action, target type, target id and data, in that order (plan R41). data is
// re-encoded from its stored text with object keys sorted and each number as stored. Sealing and
// verifying both use it, so they cannot disagree.
func Canonical(r store.ChainRow) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(r.Data))
	d.UseNumber() // a json.Number encodes as its literal text
	var data any
	if err := d.Decode(&data); err != nil {
		return nil, err
	}
	var actor *int64
	if r.ActorID != 0 {
		actor = &r.ActorID
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	// The struct fixes the field order; maps, data's objects, encode with their keys sorted.
	err := e.Encode(struct {
		Seq        int64  `json:"seq"`
		ID         int64  `json:"id"`
		At         string `json:"at"`
		Actor      *int64 `json:"actor"`
		Action     string `json:"action"`
		TargetType string `json:"targetType"`
		TargetID   string `json:"targetId"`
		Data       any    `json:"data"`
	}{r.Seq, r.ID, r.At.UTC().Format(atFormat), actor, r.Action, r.TargetType, r.TargetID, data})
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// hash returns SHA-256 of prev followed by the canonical bytes of r (plan R40).
func hash(prev []byte, r store.ChainRow) ([]byte, error) {
	c, err := Canonical(r)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write(prev)
	h.Write(c)
	return h.Sum(nil), nil
}
