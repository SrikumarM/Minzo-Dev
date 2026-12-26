// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"minzo.dev/minzo/internal/server/auditchain"
	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

func TestAuditObjectKey(t *testing.T) {
	at := time.Date(2026, 12, 9, 3, 4, 5, 0, time.UTC)
	if got := AuditObjectKey("/audit/", "daily audit", at, 7, 11, 40); got != "audit/daily-audit/20261209T030405Z-7-seq11-40.minzo-audit" {
		t.Fatal(got)
	}
}

// TestAuditBackup runs an audit job three times: the first exports every sealed row, the second
// finds nothing new and stores no file, the third exports only the rows added since. Each file
// decrypts, its chain verifies on its own, a flipped byte breaks it, and none can be restored.
func TestAuditBackup(t *testing.T) {
	ctx := context.Background()
	pool := storetest.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParsePrivate(priv)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := store.SaveBackupDestination(ctx, pool, store.BackupDestination{Name: "d", Type: "local", Path: "audit"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.SaveBackupJob(ctx, pool, store.BackupJob{Name: "audit", Kind: KindAudit, DestinationID: dest, Cron: "0 3 * * *",
		KeepLast: 1, Enabled: true, PublicKey: pub})
	if err != nil {
		t.Fatal(err)
	}
	s := (&Service{Pool: pool, MasterKey: "mk", Dir: t.TempDir(), Log: log}).Init()

	write := func(actions ...string) {
		for _, a := range actions {
			// data with a nested object and a big integer: both must survive the file unchanged.
			if err := store.Audit(ctx, pool, store.Event{Action: a, TargetType: "test", TargetID: a,
				Data: map[string]any{"z": 1, "a": map[string]any{"n": int64(9007199254740993)}}}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := auditchain.NewSealer(pool, log, auditchain.Options{}).Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	run := func() store.BackupRun {
		if _, err := store.QueueBackup(ctx, pool, job, "manual", nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.pass(ctx); err != nil {
			t.Fatal(err)
		}
		runs, err := store.ListBackupRuns(ctx, pool, job, 1)
		if err != nil || runs[0].Status != "succeeded" {
			t.Fatalf("runs %+v %v", runs, err)
		}
		return runs[0]
	}
	read := func(r store.BackupRun) (Header, []AuditRecord, []byte) {
		obj, err := s.Open(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(obj)
		obj.Close()
		h, recs, err := ReadAudit(bytes.NewReader(raw), key, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		return h, recs, raw
	}
	verify := func(recs []AuditRecord) string {
		rows := make([]store.ChainRow, len(recs))
		for i, r := range recs {
			if rows[i], err = r.ChainRow(); err != nil {
				t.Fatal(err)
			}
		}
		kind, _, err := auditchain.VerifySegment(rows)
		if err != nil {
			t.Fatal(err)
		}
		return kind
	}

	write("a.one", "a.two", "a.three")
	head, _ := store.AuditHead(ctx, pool)
	first := run()
	if first.ObjectKey == nil || first.AuditFrom == nil || *first.AuditFrom != 1 || *first.AuditTo != head.Seq {
		t.Fatalf("first run %+v, head %d", first, head.Seq)
	}
	if !strings.HasSuffix(*first.ObjectKey, ".minzo-audit") {
		t.Errorf("key %s", *first.ObjectKey)
	}
	h, recs, raw := read(first)
	if h.Kind != KindAudit || h.FromSeq != 1 || h.ToSeq != head.Seq || int64(len(recs)) != head.Seq {
		t.Fatalf("header %+v, %d records", h, len(recs))
	}
	if k := verify(recs); k != "" {
		t.Fatalf("an untouched file breaks: %s", k)
	}
	if err := Check(h, "mk", true); err == nil {
		t.Error("an audit backup passed the restore check")
	}

	// Tamper with one record's action inside the plaintext by re-encrypting an edited copy.
	opened, plain, _ := Decrypt(bytes.NewReader(raw), key)
	opened.readUnchecked()
	body, _ := io.ReadAll(plain)
	edited := bytes.Replace(body, []byte(`"a.two"`), []byte(`"a.twx"`), 1)
	var buf bytes.Buffer
	pk, _ := ParsePublic(pub)
	enc, _ := Encrypt(&buf, pk, h, "mk")
	enc.Write(edited)
	enc.Close()
	if _, trecs, err := ReadAudit(&buf, key, 1<<20); err != nil || verify(trecs) != auditchain.HashMismatch {
		t.Fatalf("a changed record was not caught: %v", err)
	}

	empty := run()
	if empty.ObjectKey != nil || empty.AuditFrom != nil {
		t.Fatalf("a run with nothing new stored %+v", empty)
	}

	write("b.one", "b.two")
	third := run()
	if third.ObjectKey == nil || *third.AuditFrom != head.Seq+1 || *third.ObjectKey == *first.ObjectKey {
		t.Fatalf("third run %+v", third)
	}
	_, recs, _ = read(third)
	if len(recs) < 2 || recs[0].Seq != head.Seq+1 || verify(recs) != "" {
		t.Fatalf("third file %+v", recs)
	}
	// the first file stays: an audit job never prunes
	if _, err := s.Open(ctx, first); err != nil {
		t.Errorf("the first file is gone: %v", err)
	}

	// A backlog bigger than one file drains in one pass, in files of at most auditFileRows rows
	// with contiguous ranges.
	defer func(n int64) { auditFileRows = n }(auditFileRows)
	auditFileRows = 2
	through := *third.AuditTo
	write("c.1", "c.2", "c.3", "c.4", "c.5")
	head, _ = store.AuditHead(ctx, pool)
	run()
	runs, _ := store.ListBackupRuns(ctx, pool, job, 100)
	next := through + 1
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if r.AuditFrom == nil || *r.AuditFrom <= through {
			continue
		}
		if r.Status != "succeeded" || *r.AuditFrom != next || *r.AuditTo-*r.AuditFrom+1 > 2 {
			t.Fatalf("split run %+v, want it to start at %d with at most 2 rows", r, next)
		}
		next = *r.AuditTo + 1
	}
	if next != head.Seq+1 {
		t.Fatalf("the split files end at %d, want %d", next-1, head.Seq)
	}
}
