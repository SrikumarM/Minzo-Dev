# ADR 0043: A single file artifact is stored as it is

> Status: Accepted 2026-11-02.

`ArtifactPublish@1` used to pack every `targetPath`, a folder or one file, into a tar.gz. A pipeline
that published `dev-build.zip` therefore stored a tar.gz that held a zip, and the object could not
be opened or downloaded as the zip.

**Decision.** A `targetPath` that is one file is uploaded as it is, under
`<project>/<pipeline>/<runId>/<artifact>/<dispatchId>/<file name>`, with a `Content-Type` from the
file's extension (`application/octet-stream` when none is known). A folder keeps the tar.gz and its
old key.

**How the shape is known.** The key has one more segment for a file, and every part of a key is
path-escaped, so the segment count is exact. `objects.FileName(key)` reads it. No migration and no
column: the old rows are all archives and have the five-segment key, so they are read correctly
with no backfill, and a column could disagree with the key. The cost is that the shape cannot be
queried in SQL; nothing needs to.

**Protocol.** `PresignRequest.file` and `CommitRequest.file` name the file; `PresignResponse.contentType`
tells the agent which `Content-Type` the signed URL needs; `ResolvedArtifact.file` and the run's
`artifacts[].file` tell readers the shape. All are optional, so an old agent still publishes
archives and a new agent still downloads them. Update agents before a pipeline publishes a single
file: an agent that does not know `file` treats a file artifact as a tar.gz, and fails at extraction
after the sha256 check.

**Download.** `ArtifactDownload@1` writes the file under its name where the archive's files would
go and does no extraction; the sha256 is checked first, as for archives. `GET
/api/runs/{id}/artifacts/{name}/download` redirects to a presigned URL whose
`response-content-disposition` is the file name (or `<artifact>.tar.gz`), so the browser saves
`dev-build.zip` as itself and the server moves no bytes. The object store signs the upload's
Content-Type and the download's Content-Disposition when it implements `objects.NamedStore`; a
store without it (the test fake) gets plain URLs.

**Agents older than this.** The shape is chosen by the agent: it sends `file` in the presign and the
commit, and an agent built before this ADR (for example 1.2.3-rc1) never does, so it packs a single
file into a tar.gz and the server stores what it is sent. The server cannot tell such a file from a
folder, so it does not refuse. Instead an agent reports the capability `singleFileArtifacts`
(`protocol.CapabilityFileArtifacts`), and the run detail adds a `warning` to every tar.gz artifact
whose agent lacks it; the run page shows the text under the artifact and an "Old agent" chip beside
"published". The fix is to update the agent (Agents, Update); the warning goes with the next run.

**Unchanged.** Immutability (insert-only rows, one name per run and attempt), the redeploy guard,
retention (it deletes the key stored in the row) and the 5 GB cap.

**Alternatives.** A `kind` column on `artifacts` was rejected as a second source of truth.
Packing a file into a tar.gz and unpacking it on the web side was rejected: it keeps the problem
this ADR removes.
