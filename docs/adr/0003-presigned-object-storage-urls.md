# ADR 0003: Object storage credentials only on the server; agents get presigned URLs

> Status: implemented in milestone M9 (`internal/server/objects`, `internal/server/api`,
> `internal/agent/executor`), with the refinements of
> [ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md).

This record explains how agents upload and download artifacts without holding object storage
keys. It is for anyone working on artifacts, caching or plugin bundles.

**Status:** Accepted (2026-10-20)

## Context

- Artifacts must be immutable and must survive for redeploys.
- Storage is S3-compatible: a cloud service or a self-hosted server. Endpoint, bucket and region
  come from `MZ_S3_ENDPOINT`, `MZ_S3_BUCKET`, `MZ_S3_REGION`; credentials come from the standard
  SDK environment or an instance role.
- Agents run on many machines. Storage keys on agents could overwrite or delete artifacts and
  defeat immutability.
- Artifacts can be large; streaming them through the server would make it a bandwidth
  bottleneck.

## Decision

- Only the server holds storage credentials.
- The agent calls `POST /api/agent/v1/artifacts/presign {dispatchId, op, artifact, size?, runId?}`
  and receives `{url, sha256?, size?}`. The URL is valid for 15 minutes, for one object and one
  method. A PUT URL also signs the archive's size.
- **Publish:** the agent tars and gzips the folder into a temporary file while computing the
  sha256, uploads it with the presigned PUT and its `Content-Length`, then calls
  `POST /artifacts/commit {dispatchId, artifact, sha256, size}`. The server checks the size with
  `HeadObject` and inserts the `artifacts` row (insert-only). The temporary file is deleted.
- **Download:** the agent asks `POST /artifacts/resolve` which run and artifacts its inputs select
  (ADR 0017), then gets a presigned GET per artifact, verifies the sha256 and extracts to
  `$(Pipeline.Workspace)/<artifact>`.
- Object keys: `<project>/<pipeline>/<runId>/<artifact>/<dispatchId>.tar.gz` in `MZ_S3_BUCKET`.
  The dispatch id was added in M9 (ADR 0017), so a late upload from a lost dispatch cannot
  overwrite another dispatch's object. A second publish with the same name in the same run fails.

## Alternatives considered

| Alternative | Why rejected |
|---|---|
| Give agents storage keys | Any agent could overwrite or delete artifacts; keys spread to every host. |
| Short-lived scoped credentials per job (token service) | Not supported uniformly across S3-compatible servers. |
| Stream uploads and downloads through the server | Server bandwidth and memory become the bottleneck; no benefit over presigning. |
| Shared network filesystem | Needs mounts and credentials on every agent; no immutability guarantee. |

## Consequences

**Positive**

- Agents hold zero cloud keys. A presigned URL is limited to one object, one operation and a
  short lifetime.
- Server load per artifact is two small API calls.
- Immutability is enforced in the database (a trigger rejects update and delete) and can be
  reinforced with bucket versioning and object lock ([security.md](../security.md)).

**Negative**

- Agents need outbound network access to the storage endpoint, not just to the server.
- One presigned PUT limits an artifact to 5 GB; multipart upload is deferred
  ([tech-debt.md](../tech-debt.md)).
- The server checks the size on commit but stores the sha256 that the agent reports; integrity is
  verified on download.
- The agent needs free disk for one archive while it publishes or downloads.
- Agents dial the storage endpoint by the host the URL signs: set `MZ_S3_PUBLIC_ENDPOINT` when
  agents reach the store under another name than the server.

Settled in M9 ([ADR 0017](0017-artifact-records-resolve-and-redeploy-runs.md)):

- Presigned URLs live 15 minutes.
- An upload that is never committed leaves no orphan for long: the presign schedules its
  deletion in `object_deletions`, the commit cancels it, and the leader's daily pass deletes the
  objects that are due ([TD-20](../tech-debt.md#resolved) resolved).
- The agent spools the archive to a temporary file, because a presigned PUT needs a
  `Content-Length`.

## Revisit when

- Artifacts above 5 GB are needed.
- Agents in a network zone cannot reach the storage endpoint.
- The storage backend offers per-job scoped credentials that work for all supported servers.
