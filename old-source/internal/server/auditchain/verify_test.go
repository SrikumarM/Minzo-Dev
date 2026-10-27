// SPDX-License-Identifier: Apache-2.0

package auditchain_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/batikair/pipelines/internal/server/auditchain"
	"github.com/batikair/pipelines/internal/server/store"
	"github.com/batikair/pipelines/internal/server/store/storetest"
)

// TestVerifyEditedRow covers AE11: with 10,000 sealed rows, an edit of row 5,000's data made with
// the trigger off is a hash mismatch at that sequence, and verify stops there.
func TestVerifyEditedRow(t *testing.T) {
	pool := storetest.New(t)
	addRows(t, pool, 10_000)
	if n := seal(t, pool); n != 10_000 {
		t.Fatalf("sealed %d rows", n)
	}
	var id int64
	pool.QueryRow(ctx, "SELECT id FROM audit_log WHERE seq = 5000").Scan(&id)
	tamper(t, pool, `UPDATE audit_log SET data = jsonb_set(data, '{n}', '0') WHERE seq = 5000`)
	r := verify(t, pool, nil)
	if r.BreakKind != auditchain.HashMismatch || r.BreakSeq != 5000 || r.BreakRowID != id || r.Count != 4999 || r.Head.Seq != 0 {
		t.Fatalf("verify %+v", r.ChainState)
	}
	if st, err := store.LoadChainState(ctx, pool); err != nil || st.OK() || st.BreakSeq != 5000 || st.BreakRowID != id {
		t.Fatalf("stored %+v, %v", st, err)
	}
}

// TestVerifyAnchor covers AE12: after a superuser deletes row 5,000 and recomputes the whole
// chain, verify passes on its own and fails against the earlier head as anchor.
func TestVerifyAnchor(t *testing.T) {
	pool := storetest.New(t)
	addRows(t, pool, 10_000)
	seal(t, pool)
	before := verify(t, pool, nil)
	if !before.OK() || before.Head.Seq != 10_000 {
		t.Fatalf("verify %+v", before.ChainState)
	}
	mid := before.Head
	pool.QueryRow(ctx, "SELECT seq, hash FROM audit_log WHERE seq = 4000").Scan(&mid.Seq, &mid.Hash)

	// The recompute: the same sealer re-chains every row once the chain fields are cleared.
	tamper(t, pool, "DELETE FROM audit_log WHERE seq = 5000")
	tamper(t, pool, "UPDATE audit_log SET seq = NULL, prev_hash = NULL, hash = NULL")
	if n := seal(t, pool); n != 9999 {
		t.Fatalf("resealed %d rows", n)
	}
	if r := verify(t, pool, nil); !r.OK() || r.Count != 9999 {
		t.Fatalf("verify without anchor %+v", r.ChainState)
	}
	// Rows before the deleted one keep their hashes, so an anchor there still holds.
	if r := verify(t, pool, &auditchain.Anchor{Seq: mid.Seq, Hash: mid.Hash}); !r.OK() {
		t.Fatalf("verify against seq 4000 %+v", r.ChainState)
	}
	for _, seq := range []int64{9999, 10_000} {
		r := verify(t, pool, &auditchain.Anchor{Seq: seq, Hash: before.Head.Hash})
		if r.BreakKind != auditchain.AnchorMissing || r.BreakSeq != seq {
			t.Errorf("verify against %d %+v", seq, r.ChainState)
		}
	}
}

// TestVerifyBreaks covers R45: a deleted sealed row is a sequence gap at its sequence, and a
// changed previous hash a previous-hash mismatch.
func TestVerifyBreaks(t *testing.T) {
	pool := storetest.New(t)
	addRows(t, pool, 5)
	seal(t, pool)
	var id4 int64
	pool.QueryRow(ctx, "SELECT id FROM audit_log WHERE seq = 4").Scan(&id4)
	tamper(t, pool, `UPDATE audit_log SET prev_hash = sha256('x'::bytea) WHERE seq = 4`)
	if r := verify(t, pool, nil); r.BreakKind != auditchain.PrevHashMismatch || r.BreakSeq != 4 || r.BreakRowID != id4 || r.Count != 3 {
		t.Fatalf("changed prev_hash: %+v", r.ChainState)
	}
	tamper(t, pool, "DELETE FROM audit_log WHERE seq = 2")
	if r := verify(t, pool, nil); r.BreakKind != auditchain.SequenceGap || r.BreakSeq != 2 || r.BreakRowID != 0 || r.Count != 1 {
		t.Fatalf("deleted row: %+v", r.ChainState)
	}
}

// TestVerifyEmpty covers R45: an empty chain verifies with count 0, and verify reports the
// count and age of rows not yet sealed.
func TestVerifyEmpty(t *testing.T) {
	pool := storetest.New(t)
	if _, err := store.LoadChainState(ctx, pool); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("state before any verify: %v", err)
	}
	if r := verify(t, pool, nil); !r.OK() || r.Count != 0 || r.Head.Seq != 0 || r.Unsealed != 0 || r.OldestUnsealed != nil {
		t.Fatalf("empty: %+v", r)
	}
	addRows(t, pool, 2)
	r := verify(t, pool, nil)
	if !r.OK() || r.Count != 0 || r.Unsealed != 2 || r.OldestUnsealed == nil {
		t.Fatalf("unsealed: %+v", r)
	}
	if st, err := store.LoadChainState(ctx, pool); err != nil || !st.OK() || !st.CheckedAt.Equal(r.CheckedAt) {
		t.Fatalf("stored %+v, %v", st, err)
	}
}

// TestParseAnchor covers the anchor form of R46, <seq>:<hash> as the head log line gives them.
func TestParseAnchor(t *testing.T) {
	h := sha256.Sum256(nil)
	full := hex.EncodeToString(h[:])
	if a, err := auditchain.ParseAnchor("12:" + full); err != nil || a.Seq != 12 || string(a.Hash) != string(h[:]) {
		t.Fatalf("anchor %+v, %v", a, err)
	}
	for _, s := range []string{"", "12", "0:" + full, "x:" + full, "12:abc", "12:" + full[:62]} {
		if _, err := auditchain.ParseAnchor(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}
