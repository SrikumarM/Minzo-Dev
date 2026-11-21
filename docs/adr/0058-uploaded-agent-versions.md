# ADR 0058: Uploaded agent versions, update and rollback

> Status: Accepted 2026-11-21. Extends [ADR 0034](0034-agent-self-update.md) and [ADR 0041](0041-agent-downloads-page.md). Closes TD-270.

## Context

Publishing a new agent build meant copying the binaries that `build-agents.sh` produced into
`deploy/server/agents/`, building a server image around them, and rolling that image out
(TD-270). The server read each binary once, at its first update offer, cached the hash in a
`sync.Once`, and served exactly one version. So the fleet's agent version was a property of the
server image, there was nothing to choose between, and there was no way back from a bad build
except another image.

**A real bug was waiting behind that.** `api/agentapi.go` answered a heartbeat with
`agentRelease(os, arch)` — the newest build — whatever version the agent had actually been asked
for in `update_requested_version`. With only one version in existence that could never show. The
moment a second one exists it is a trap: an agent asked for 1.4.0 is handed 1.5.0, installs it,
reports 1.5.0, never matches the version it was asked for, and an agent with a pending update
claims no work (`store/dispatches.go`), so it sits drained for ever. Rollback could not be built
on top of that, and fixing it is the first commit of this work.

## Decision

**Agent versions are uploaded in the UI and kept in the artifact bucket.** `agent_versions` and
`agent_version_files` (migration `0037_agent_versions.sql`) hold several versions; a **Versions**
tab on the existing Downloads screen publishes them; `POST /api/agents/{id}/update` and
`POST /api/pools/{id}/agents/update` take an optional `{"version": "1.4.0"}` and will install an
older one, which is the rollback.

**The heartbeat offers the version that was asked for.** `agentRelease` takes a version; an empty
one still means the newest, so every caller that wants "whatever is current" is unchanged. A
version the server does not hold is an error rather than a different build.

### The version comes from the file name, and the agent is the only thing that verifies it

The agent binaries are built without ldflags, so `go version -m` reports `mod (devel)` and nothing
inside the file carries its version. The server therefore **cannot** check that a binary is the
version it is uploaded as. What it checks is the name, against five anchored patterns, and the
leading bytes, against the kind that name claims:

| Name | Kind | Platform | Must start with |
|---|---|---|---|
| `minzo-client-linux-amd64-<version>` | binary | linux/amd64 | `\x7fELF` |
| `minzo-client-windows-amd64-<version>.exe` | binary | windows/amd64 | `MZ` |
| `minzo-client-linux-amd64-<version>.tar.gz` | package | linux/amd64 | `\x1f\x8b` |
| `install-agent-<version>.sh` | script | linux | valid UTF-8 |
| `install-agent-<version>.ps1` | script | windows | valid UTF-8 |

The version grammar is `[0-9]+(\.[0-9]+){0,3}(-[0-9A-Za-z]+)?`, at most 40 bytes. **The suffix
holds no dot, and that is a decision rather than a simplification**: allow one and
`minzo-client-linux-amd64-1.4.0-rc.1.tar.gz` parses two ways — as version `1.4.0-rc.1` of the
Linux package, and as version `1.4.0-rc.1.tar.gz` of the bare binary. A name with two readings is
how a file ends up stored as something it is not, so that name is refused outright. The grammar
also excludes every character the fielded agent's own `DownloadUpdate` guard refuses, so the
server cannot mint a URL its own agent would reject.

The bytes are checked **against the kind the name claims, not against any of the four headers**.
An ELF binary uploaded as the `.tar.gz`, or a Windows executable uploaded under the Linux binary's
name, is refused — an any-of check would have accepted both.

**The agent is the verifier.** `StageUpdate` downloads the offer, checks its SHA-256, then runs
`<new binary> version` and refuses a mismatch, keeping its old executable in place and reporting
`failed` with the message. That was already the client's behaviour and needed no change. What is
new is `agents.update_failed_version`, because the heartbeat clears `update_requested_version` on
a failure, so without a column nothing recorded *which* version failed; the version row now shows
a failure count, which is the one place a bad upload is visible before it reaches the rest of the
fleet. The upload dialog says all of this in as many words.

**Nothing verifies the install scripts or the `.tar.gz`, ever.** No agent runs them. The
unversioned `install-agent.sh` resolves to the newest upload, and a new machine fetches it from
this server and runs it as root. Its published `.sha256` is computed by the same server from the
same bytes, so it shows only that the download was not altered in transit — it is no protection
against whoever uploaded the file. This is stated in the dialog and in
[security.md](../security.md) because it is the sharpest edge of the feature.

### `agents.versions` is a new permission

Global, not ownable, and granted by the migration to every role already holding `tasks.import`.
The justification is that both ship code agents execute as their service account: a task bundle,
and now the agent binary itself. `agents.update` was deliberately **not** reused — that permission
moves agents between builds an administrator already published, which is a much smaller power than
choosing what those builds are.

Upload and delete are **session only**, which the plan did not call for and `tasks.import` is not.
The reason is the blast radius: a leaked API token that can upload would be able to push a binary
of its choosing to every agent on the next update, with no browser session and no human present.
The cost is that uploads cannot be scripted, which is accepted — publishing an agent build is a
deliberate, occasional act, and the file has to come from somewhere a person chose.

### Files are immutable, and keys carry a random part

A second upload of the same file in the same version is `409`. Replacing an object while an agent
is part-way through downloading it would break that agent's checksum, so a stored file is never
overwritten; a new version is the only way forward.

The object key is `agent-versions/<version>/<random>/<file>`, **not** `agent-versions/<version>/<file>`
as the plan had it. Without the random part a refused or racing upload computes the same key as the
row that won, and the loser's `WithoutCancel` cleanup deletes the winner's bytes — bytes an agent
may be downloading. `plugins.Import` already does this for the same reason. `object_key` is also
`UNIQUE`, so no two rows can name one object and have either one's delete remove the other's data.

### Delete is refused only while a version is in use

A version goes when no agent reports it and none has it requested; otherwise `409 in_use` naming
both counts. The version row is taken `FOR UPDATE`, which is the row an update request share-locks,
so a request cannot slip in between the counts and the delete. The objects are queued into the
existing `object_deletions` table **in the same transaction**: no orphan object, and no row
without its object.

**Deleting the newest version is allowed.** Which version is current is derived from what agents
report, not stored, so a rule against deleting the newest would leave a bad upload undeletable —
the opposite of what this feature is for. The UI warns instead.

The share lock on the update side is load-bearing and subtle. The version is resolved *before* the
transaction opens, because `RequestPoolUpdate` calls back while its own cursor is still open, so
without the lock a delete can commit in between and the agent is left asking for a version that is
gone — drained for ever, the very failure this ADR starts with. A missing row at lock time is
therefore a `409`, not something to tolerate. An offer that came from `MZ_AGENT_DIR` has no row and
nothing can delete it; it is told apart by its URL, since an upload's URL always carries its
version.

### Serving always streams, and never redirects

`/download/{name}` moved into the `api` package so it can reach the bucket, but it stays mounted in
`cli/serve.go` rather than joining the route table: it is served without sign-in, so a new machine
can fetch the agent before it has any credential, and a row in that table would have to carry a
permission. It is held off during a backup restore, like the git proxy beside it, because it now
reads the database.

**It never redirects and never hands out a presigned URL.** The agent's `DownloadUpdate` refuses a
redirect outright and will not follow an address off this server, so either would break every
self-update. The bytes are streamed through the server.

The update offer carries the **versioned** file name. The unversioned name resolves to the newest
upload, so offering it for a rollback would hand the agent bytes whose checksum does not match
what it was told to expect.

Uploads stream the other way with `objects.S3.Upload` and an `io.TeeReader` hash, capped by
`http.MaxBytesReader` at 256 MiB — the same limit the agent's own downloader reads with, so
nothing can be stored that every agent would truncate. **Not a presigned browser PUT**: an on-prem
bucket usually has no CORS rules, and the server would have to trust a hash a browser computed over
bytes the server never saw. Because the digest is taken as the bytes pass through, the recorded
SHA-256 is of what the server actually stored.

### Resolution happens in one place

`agentRelease` reads the database rather than a process cache, so an upload is offered without
restarting the server and replicas agree. The `sync.Once`, and the cached `agent_binary_missing`
503 it used to pin, are gone. The cost is one indexed read, taken once per request that judges a
fleet rather than once per agent, and the pool route resolves its offers before opening its
transaction. One resolver — newest by the same comparison the update button uses, ties broken by
`created_at DESC, version DESC` so every replica picks the same file — serves the version list, the
download, the update offer and the downloads page, so none of them can disagree about which file is
current.

## Consequences

- **The newest-only behaviour is unchanged without a body.** `POST .../update` with no body, or
  `{}`, still asks for the newest, so the existing UI and any script keep working.
- **`agents.update` can now downgrade.** A holder of it can send agents to any version still
  uploaded, including an old one with a known problem. That is the rollback, and it is the same
  permission that could already move agents; the bound is which versions exist, so deleting a
  version an operator must never go back to is the control.
- **The first upload under a name makes the server image's copy unreachable**, including for a
  rollback: the disk fallback is per name, and applies only while nothing is uploaded under that
  name. An operator who wants to be able to return to the build the fleet runs today must upload
  that build before uploading a newer one. This is in [agents.md](../agents.md).
- **The version on a row is only what the uploader called the file** until an agent has run it.
  TD-271 records that the server trusts the name.
- **A failure count above zero means that binary did not run.** It is per version, and it is the
  signal to stop rolling out rather than a cosmetic badge.
- **Stop every old replica before using the Versions tab.** Migration 0037 only adds tables and a
  nullable column, so an old replica does not error — which is the trap. An old replica still
  answers a heartbeat with its own newest build whatever version was requested, so a rollback
  requested through a new replica is carried out correctly only for agents whose next heartbeat
  reaches a new replica; one that reaches an old replica is handed the wrong build and drains, which
  is exactly the bug this ADR opens with. An old replica also ignores uploads entirely and keeps
  serving the binaries its image was built with.
- **`MZ_AGENT_DIR` is now a fallback**, not the source. The claim in
  [configuration.md](../configuration.md) that the server hashes a binary once and must be
  restarted after a binary is replaced is no longer true of uploads, and the hash of a disk copy is
  re-read when its size or modification time changes.
- **An upload cannot be scripted**, since the route is session only. A build pipeline that wants to
  publish an agent must put the files somewhere a person uploads them from.
- **The bucket is now required for this feature.** A server with no object store answers
  `503 unavailable` on upload and keeps serving its image's binaries.
