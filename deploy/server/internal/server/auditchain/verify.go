// SPDX-License-Identifier: Apache-2.0

package auditchain

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// The kinds of chain break Verify reports (plan R45, R46).
const (
	SequenceGap      = "sequence gap"
	PrevHashMismatch = "previous-hash mismatch"
	HashMismatch     = "hash mismatch"
	AnchorMissing    = "anchor missing"
)

// Anchor is a sequence and hash taken from a head log line or an earlier verify (plan R46).
type Anchor struct {
	Seq  int64
	Hash []byte
}

// ParseAnchor reads an anchor written <seq>:<hex hash>.
func ParseAnchor(s string) (Anchor, error) {
	seq, h, _ := strings.Cut(s, ":")
	n, err := strconv.ParseInt(seq, 10, 64)
	b, herr := hex.DecodeString(h)
	if err != nil || n < 1 || herr != nil || len(b) != len(zero) {
		return Anchor{}, errors.New("anchor must be <sequence>:<64 hex digits>")
	}
	return Anchor{Seq: n, Hash: b}, nil
}

// Report is a verify result with the unsealed rows at the time: their count, and the time of the
// oldest, nil when none (plan R45).
type Report struct {
	store.ChainState
	Unsealed       int64
	OldestUnsealed *time.Time
}

// Verify walks the whole chain in sequence order and stops at the first sequence gap,
// previous-hash mismatch or hash mismatch. With an anchor it also fails when the anchor's
// sequence is gone or carries another hash. Only a verify without an anchor stores its result in
// audit_chain_state: an anchor is the caller's own cross-check, and one they made up must not mark
// the shared chain state broken.
// shortcut: verify walks the whole chain on every call, about 20 s at 2 million rows, verify from a checkpoint signed outside the database when a full walk passes 30 s (TD-93)
func Verify(ctx context.Context, db store.DB, anchor *Anchor) (Report, error) {
	var st store.ChainState
	prev := zero
	var err error
	walkErr := store.AuditChain(ctx, db, func(r store.ChainRow) bool {
		var h []byte
		switch {
		case r.Seq != st.Count+1:
			st.BreakKind, st.BreakSeq = SequenceGap, st.Count+1
		case !bytes.Equal(r.PrevHash, prev):
			st.BreakKind, st.BreakSeq, st.BreakRowID = PrevHashMismatch, r.Seq, r.ID
		default:
			if h, err = hash(prev, r); err != nil {
				return false
			}
			if !bytes.Equal(h, r.Hash) {
				st.BreakKind, st.BreakSeq, st.BreakRowID = HashMismatch, r.Seq, r.ID
			} else if anchor != nil && anchor.Seq == r.Seq && !bytes.Equal(anchor.Hash, r.Hash) {
				st.BreakKind, st.BreakSeq, st.BreakRowID = AnchorMissing, r.Seq, r.ID
			}
		}
		if st.BreakKind != "" {
			return false
		}
		st.Count, prev = r.Seq, r.Hash
		st.Head = store.ChainLink{Seq: r.Seq, Hash: r.Hash, At: r.At}
		return true
	})
	if err = errors.Join(walkErr, err); err != nil {
		return Report{}, err
	}
	if st.BreakKind == "" && anchor != nil && anchor.Seq > st.Count {
		st.BreakKind, st.BreakSeq = AnchorMissing, anchor.Seq
	}
	if st.BreakKind != "" {
		st.Head = store.ChainLink{} // a break has no head (audit_chain_state)
	}
	rep := Report{ChainState: st}
	rep.CheckedAt = time.Now().Truncate(time.Microsecond) // as stored, so a later read matches
	if rep.Unsealed, rep.OldestUnsealed, err = store.UnsealedAuditStats(ctx, db); err != nil {
		return Report{}, err
	}
	if anchor != nil {
		return rep, nil
	}
	return rep, store.SaveChainState(ctx, db, rep.ChainState)
}

// VerifySegment checks rows taken out of the chain, such as an audit log backup file: consecutive
// sequences, each previous hash the hash of the row before it, and each hash recomputed. The first
// row's previous hash is taken as given, so it proves the segment is intact, not that it links to
// the live log. It returns the first break, kind "" when there is none.
func VerifySegment(rows []store.ChainRow) (kind string, seq int64, err error) {
	for i, r := range rows {
		if i > 0 {
			switch p := rows[i-1]; {
			case r.Seq != p.Seq+1:
				return SequenceGap, p.Seq + 1, nil
			case !bytes.Equal(r.PrevHash, p.Hash):
				return PrevHashMismatch, r.Seq, nil
			}
		}
		h, err := hash(r.PrevHash, r)
		if err != nil {
			return "", 0, err
		}
		if !bytes.Equal(h, r.Hash) {
			return HashMismatch, r.Seq, nil
		}
	}
	return "", 0, nil
}
