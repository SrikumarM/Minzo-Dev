// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"minzo.dev/minzo/internal/server/store"
)

// KindAudit is the job kind and header kind of an audit log backup.
const KindAudit = "audit"

// auditFileRows caps the rows of one audit file, so the first run of a job on a long history does
// not write one file too large for the Audit log's Load to open. A var so tests can lower it.
var auditFileRows int64 = 50_000

// AuditRecord is one line of an audit log backup: the fields the chain hash covers, in the form it
// covers them, and the actor's username at export time, for display only (it is not hashed, and
// the user may since have been renamed or deleted).
type AuditRecord struct {
	Seq        int64           `json:"seq"`
	ID         int64           `json:"id"`
	At         time.Time       `json:"at"`
	ActorID    *int64          `json:"actorId"`
	Actor      string          `json:"actor,omitempty"`
	Action     string          `json:"action"`
	TargetType string          `json:"targetType"`
	TargetID   string          `json:"targetId"`
	Data       json.RawMessage `json:"data"` // the stored JSON text, never round-tripped through a map
	PrevHash   string          `json:"prevHash"`
	Hash       string          `json:"hash"`
}

// ChainRow returns r as the hash chain covers it.
func (r AuditRecord) ChainRow() (store.ChainRow, error) {
	prev, err := hex.DecodeString(r.PrevHash)
	if err != nil {
		return store.ChainRow{}, fmt.Errorf("sequence %d: prevHash: %w", r.Seq, err)
	}
	h, err := hex.DecodeString(r.Hash)
	if err != nil {
		return store.ChainRow{}, fmt.Errorf("sequence %d: hash: %w", r.Seq, err)
	}
	c := store.ChainRow{ID: r.ID, At: r.At, Action: r.Action, TargetType: r.TargetType, TargetID: r.TargetID,
		Data: r.Data, Seq: r.Seq, PrevHash: prev, Hash: h}
	if r.ActorID != nil {
		c.ActorID = *r.ActorID
	}
	return c, nil
}

// AuditObjectKey is <prefix>/<job>/<UTC time>-<run>-seq<from>-<to>.minzo-audit: every run writes a
// file of its own, never appended to, and the name says when it ran and which rows it holds.
func AuditObjectKey(prefix, job string, at time.Time, run, from, to int64) string {
	return objectKey(prefix, job, fmt.Sprintf("%s-%d-seq%d-%d.minzo-audit", at.UTC().Format("20060102T150405Z"), run, from, to))
}

// auditBackup exports the sealed audit rows after the job's watermark, up to the chain head read
// now and at most auditFileRows of them, into a new file. When rows remain it queues another run,
// which this pass claims next, so a backlog drains in files of a fixed size. With nothing new it
// stores no file and the run succeeds with no object.
func (s *Service) auditBackup(ctx context.Context, run store.BackupRun, job store.BackupJob, dest store.BackupDestination, b Target) (string, int64, error) {
	after, err := store.AuditWatermark(ctx, s.Pool, job.ID)
	if err != nil {
		return "", 0, err
	}
	head, err := store.AuditHead(ctx, s.Pool)
	if err != nil {
		return "", 0, err
	}
	if head.Seq <= after {
		s.Log.Info("audit backup found no new rows", "job", job.Name, "through", after)
		return "", 0, nil
	}
	from, to := after+1, min(head.Seq, after+auditFileRows)
	h, err := s.header(ctx)
	if err != nil {
		return "", 0, err
	}
	h.Kind, h.FromSeq, h.ToSeq = KindAudit, from, to
	key := AuditObjectKey(dest.Prefix, job.Name, time.Now(), run.ID, from, to)
	size, err := s.upload(ctx, job, b, key, h, func(ctx context.Context, w io.Writer) error { return s.writeAudit(ctx, w, from, to) })
	if err != nil {
		return "", 0, err
	}
	if err := store.SetBackupAuditRange(ctx, s.Pool, run.ID, from, to); err != nil {
		return "", 0, err
	}
	if to < head.Seq {
		if _, err := store.QueueBackup(ctx, s.Pool, job.ID, "manual", nil, nil); err != nil {
			s.Log.Error("queue the next audit backup file", "job", job.Name, "err", err)
		}
	}
	s.Log.Info("audit backup stored", "job", job.Name, "key", key, "from", from, "to", to, "bytes", size)
	return key, size, nil
}

// writeAudit writes the rows from..to as JSON lines, and fails when any sequence is missing, so a
// file never silently holds less than its name says.
func (s *Service) writeAudit(ctx context.Context, w io.Writer, from, to int64) error {
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	next := from
	err := store.AuditSegment(ctx, s.Pool, from, to, func(r store.ChainRow, actor string) error {
		if r.Seq != next {
			return fmt.Errorf("audit sequence %d is missing", next)
		}
		next++
		rec := AuditRecord{Seq: r.Seq, ID: r.ID, At: r.At.UTC(), Actor: actor, Action: r.Action, TargetType: r.TargetType,
			TargetID: r.TargetID, Data: r.Data, PrevHash: hex.EncodeToString(r.PrevHash), Hash: hex.EncodeToString(r.Hash)}
		if r.ActorID != 0 {
			rec.ActorID = &r.ActorID
		}
		return enc.Encode(rec)
	})
	if err != nil {
		return err
	}
	if next != to+1 {
		return fmt.Errorf("audit sequences %d to %d are missing", next, to)
	}
	return bw.Flush()
}

// ErrTooLarge refuses an audit backup bigger than the viewer's limit.
var ErrTooLarge = errors.New("the audit backup is too large to view")

// ReadAudit decrypts an audit log backup with key and returns its header and records. It refuses a
// database backup, and a body over limit bytes decrypted (ErrTooLarge). Nothing is written anywhere.
func ReadAudit(r io.Reader, key *ecdh.PrivateKey, limit int64) (Header, []AuditRecord, error) {
	h, plain, err := Decrypt(r, key)
	if err != nil {
		return h, nil, err
	}
	if h.Kind != KindAudit {
		return h, nil, errors.New("this file is a database backup, not an audit log backup")
	}
	// Nothing runs what an audit file holds, and the viewer checks its hash chain, so a file from
	// another server, or from before backups were signed, is read as it is.
	h.readUnchecked()
	lr := &io.LimitedReader{R: plain, N: limit + 1}
	dec := json.NewDecoder(lr)
	var recs []AuditRecord
	for {
		var rec AuditRecord
		err := dec.Decode(&rec)
		if errors.Is(err, io.EOF) {
			break
		}
		if lr.N <= 0 {
			return h, nil, ErrTooLarge
		}
		if err != nil {
			return h, nil, fmt.Errorf("the audit backup does not decrypt or is damaged: %w", err)
		}
		recs = append(recs, rec)
	}
	if lr.N <= 0 {
		return h, nil, ErrTooLarge
	}
	return h, recs, nil
}

// Open opens the stored file of a succeeded run, for the Audit log's Load.
func (s *Service) Open(ctx context.Context, run store.BackupRun) (io.ReadCloser, error) {
	if run.ObjectKey == nil {
		return nil, errors.New("the run stored no file")
	}
	b, err := s.runBucket(ctx, run)
	if err != nil {
		return nil, err
	}
	return b.Get(ctx, *run.ObjectKey)
}
