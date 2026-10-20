# ADR 0003: Object storage credentials only on the server; agents get presigned URLs

> Status: design specification (Phase A). Not implemented yet.

This record explains how agents upload and download artifacts without holding object storage
keys. It is for anyone working on artifacts, caching or plugin bundles.

**Status:** Accepted (2026-10-20)

## Context

- Artifacts must be immutable and must survive for redeploys.
- Storage is S3-compatible: a cloud service or a self-hosted server. Endpoint, bucket and region
  come from `CI_S3_ENDPOINT`, `CI_S3_BUCKET`, `CI_S3_REGION`; credentials come from the standard
  SDK environment or an instance role.
- Agents run on many machines. Storage keys on agents could overwrite or delete artifacts and
  defeat immutability.
- Artifacts can be large; streaming them through the server would make it a bandwidth
  bottleneck.

## Decision

- Only the server holds storage credentials.
- The agent calls `POST /api/agent/v1/artifacts/presign {dispatchId, op, artifact, runId?}` and
  receives `{url, headers, sha256?}`.
- **Publish:** the agent tars and gzips the folder while streaming and computing sha256, uploads
  with the presigned PUT, then calls `POST /artifacts/commit {dispatchId, artifact, sha256, size}`.
  The server checks the size with `HeadObject` and inserts the `artifacts` row (insert-only).
- **Download:** presigned GET; the agent verifies the sha256 and extracts to
  `$(Pipeline.Workspace)/<artifact>`.
- Object keys: `<bucket>/<project>/<pipeline>/<runId>/<artifact>.tar.gz`. A second publish with the
  same name in the same run fails.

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
- An upload that is never committed leaves an orphan object; cleanup is TBD (M9).
- Presigned URL lifetime is TBD (M9).

## Revisit when

- Artifacts above 5 GB are needed.
- Agents in a network zone cannot reach the storage endpoint.
- The storage backend offers per-job scoped credentials that work for all supported servers.
