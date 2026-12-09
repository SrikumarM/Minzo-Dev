// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// AgentVersionFile is one uploaded file of one agent version (ADR 0058). Kind is "binary" (what
// a self-updating agent downloads, one per version and platform), "package" or "script".
type AgentVersionFile struct {
	Version    string    `json:"version"`
	Name       string    `json:"name"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch,omitempty"`
	Kind       string    `json:"kind"`
	ObjectKey  string    `json:"-"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	UploadedAt time.Time `json:"-"`
}

// AgentVersion is one uploaded version with its files. Running, Updating and Failed are derived
// from the agents table when the version is read; nothing about them is stored, because they
// change on every heartbeat.
type AgentVersion struct {
	Version   string
	CreatedBy string
	CreatedAt time.Time
	Files     []AgentVersionFile
	Running   int
	Updating  int
	Failed    int
	Default   bool
}

const agentFileCols = `version, name, os, arch, kind, object_key, size, sha256, uploaded_at`

func scanAgentFiles(rows pgx.Rows) ([]AgentVersionFile, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AgentVersionFile, error) {
		var f AgentVersionFile
		err := r.Scan(&f.Version, &f.Name, &f.OS, &f.Arch, &f.Kind, &f.ObjectKey, &f.Size, &f.SHA256, &f.UploadedAt)
		return f, err
	})
}

// ListAgentVersions returns every uploaded version, newest upload first, with its files and the
// counts of agents that report it, are updating to it, and failed on it.
func ListAgentVersions(ctx context.Context, db DB) ([]AgentVersion, error) {
	rows, err := db.Query(ctx, `SELECT v.version, coalesce(u.username, ''), v.created_at,
			(SELECT count(*) FROM agents a WHERE a.version = v.version),
			(SELECT count(*) FROM agents a WHERE a.update_requested_version = v.version),
			(SELECT count(*) FROM agents a WHERE a.update_failed_version = v.version), v.is_default
		FROM agent_versions v LEFT JOIN users u ON u.id = v.created_by
		ORDER BY v.created_at DESC, v.version DESC`)
	if err != nil {
		return nil, err
	}
	vs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AgentVersion, error) {
		var v AgentVersion
		err := r.Scan(&v.Version, &v.CreatedBy, &v.CreatedAt, &v.Running, &v.Updating, &v.Failed, &v.Default)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = db.Query(ctx, `SELECT `+agentFileCols+` FROM agent_version_files ORDER BY version, name`)
	if err != nil {
		return nil, err
	}
	files, err := scanAgentFiles(rows)
	if err != nil {
		return nil, err
	}
	byVersion := map[string]int{}
	for i, v := range vs {
		byVersion[v.Version] = i
	}
	for _, f := range files {
		if i, ok := byVersion[f.Version]; ok {
			vs[i].Files = append(vs[i].Files, f)
		}
	}
	return vs, nil
}

// DefaultAgentVersion is the version an admin marked as the default, or "" for none.
func DefaultAgentVersion(ctx context.Context, db DB) (string, error) {
	var v string
	err := db.QueryRow(ctx, "SELECT version FROM agent_versions WHERE is_default").Scan(&v)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetDefaultAgentVersion makes version the default, or clears the default when version is "".
// ErrNotFound means no such version is uploaded.
func SetDefaultAgentVersion(ctx context.Context, db DB, version string) error {
	// Two statements: the unique index on the flag is checked row by row, so the old default is
	// cleared before the new one is set.
	if _, err := db.Exec(ctx, "UPDATE agent_versions SET is_default = false WHERE is_default"); err != nil || version == "" {
		return err
	}
	return affected(db.Exec(ctx, "UPDATE agent_versions SET is_default = true WHERE version = $1", version))
}

// AgentFilesNamed returns every uploaded file called name, newest upload first. Picking which of
// them is "the newest version" is left to the caller, so that one version comparison decides it
// everywhere; the order here only breaks ties the same way on every replica.
func AgentFilesNamed(ctx context.Context, db DB, name string) ([]AgentVersionFile, error) {
	rows, err := db.Query(ctx, `SELECT `+agentFileCols+` FROM agent_version_files f
		JOIN agent_versions v USING (version) WHERE f.name = $1
		ORDER BY v.created_at DESC, f.version DESC`, name)
	if err != nil {
		return nil, err
	}
	return scanAgentFiles(rows)
}

// InsertAgentVersionFile records an uploaded file, creating its version row if this is its first
// file. A second upload of the same name in the same version is ErrConflict: a file is immutable,
// because replacing an object while an agent is downloading it breaks that agent's checksum.
func InsertAgentVersionFile(ctx context.Context, tx pgx.Tx, f AgentVersionFile, actor int64) error {
	var by *int64
	if actor != 0 {
		by = &actor
	}
	if _, err := tx.Exec(ctx, `INSERT INTO agent_versions (version, created_by) VALUES ($1, $2)
		ON CONFLICT (version) DO NOTHING`, f.Version, by); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO agent_version_files
		(version, name, os, arch, kind, object_key, size, sha256, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		f.Version, f.Name, f.OS, f.Arch, f.Kind, f.ObjectKey, f.Size, f.SHA256, by)
	return conflict(err)
}

// LockAgentVersion takes a share lock on version's row, so a delete cannot run between the check
// that a version exists and the update request that points agents at it. ErrNotFound when the
// version was never uploaded.
func LockAgentVersion(ctx context.Context, tx pgx.Tx, version string) error {
	var v string
	return one(tx.QueryRow(ctx, "SELECT version FROM agent_versions WHERE version = $1 FOR SHARE", version).Scan(&v))
}

// AgentVersionInUse is how many agents hold a version back from being deleted.
type AgentVersionInUse struct {
	Running   int
	Requested int
}

// DeleteAgentVersion deletes version and queues its objects for deletion in the same transaction,
// so no object is left without a row and no row without its object. The version row is taken FOR
// UPDATE first, which is the same row an update request share-locks, so a request cannot slip in
// between the counts and the delete. An agent that reports the version or has it requested blocks
// the delete and is returned in the counts.
func DeleteAgentVersion(ctx context.Context, tx pgx.Tx, version string) (AgentVersionInUse, error) {
	var use AgentVersionInUse
	var v string
	if err := one(tx.QueryRow(ctx, "SELECT version FROM agent_versions WHERE version = $1 FOR UPDATE", version).Scan(&v)); err != nil {
		return use, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE version = $1),
		count(*) FILTER (WHERE update_requested_version = $1) FROM agents`, version).
		Scan(&use.Running, &use.Requested); err != nil {
		return use, err
	}
	if use.Running > 0 || use.Requested > 0 {
		return use, ErrConflict
	}
	// now(), not a grace period: these objects are reachable only through the rows going away in
	// this transaction, so nothing can still be downloading them after it commits.
	if _, err := tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at)
		SELECT object_key, now() FROM agent_version_files WHERE version = $1
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, version); err != nil {
		return use, err
	}
	// The files cascade with the version row.
	_, err := tx.Exec(ctx, "DELETE FROM agent_versions WHERE version = $1", version)
	return use, err
}

// DeleteAgentVersionFile deletes one file (one platform) of a version and queues its object, leaving
// the version's other files in place; the version row is dropped only when its last file goes. The
// version row is taken FOR UPDATE first, the same row an update request share-locks. A binary is
// blocked by an agent of its own os/arch that reports or has requested this version; a script or
// package is never in use, because no agent runs it. ErrNotFound when the version or the file is
// unknown, ErrConflict when it is in use.
func DeleteAgentVersionFile(ctx context.Context, tx pgx.Tx, version, name string) (AgentVersionInUse, error) {
	var use AgentVersionInUse
	var v string
	if err := one(tx.QueryRow(ctx, "SELECT version FROM agent_versions WHERE version = $1 FOR UPDATE", version).Scan(&v)); err != nil {
		return use, err
	}
	var f AgentVersionFile
	if err := one(tx.QueryRow(ctx, "SELECT os, arch, kind, object_key FROM agent_version_files WHERE version = $1 AND name = $2",
		version, name).Scan(&f.OS, &f.Arch, &f.Kind, &f.ObjectKey)); err != nil {
		return use, err
	}
	if f.Kind == "binary" {
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE version = $1),
			count(*) FILTER (WHERE update_requested_version = $1)
			FROM agents WHERE os = $2 AND arch = $3`, version, f.OS, f.Arch).
			Scan(&use.Running, &use.Requested); err != nil {
			return use, err
		}
		if use.Running > 0 || use.Requested > 0 {
			return use, ErrConflict
		}
	}
	// now(): the object is reachable only through the row going away in this transaction.
	if _, err := tx.Exec(ctx, `INSERT INTO object_deletions (object_key, due_at) VALUES ($1, now())
		ON CONFLICT (object_key) DO UPDATE SET due_at = least(object_deletions.due_at, now())`, f.ObjectKey); err != nil {
		return use, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM agent_version_files WHERE version = $1 AND name = $2", version, name); err != nil {
		return use, err
	}
	// Drop the now-empty version so the list never shows a version with no files.
	var left int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_version_files WHERE version = $1", version).Scan(&left); err != nil {
		return use, err
	}
	if left == 0 {
		_, err := tx.Exec(ctx, "DELETE FROM agent_versions WHERE version = $1", version)
		return use, err
	}
	return use, nil
}
