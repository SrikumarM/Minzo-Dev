# ADR 0034: Dashboard-requested, same-server agent self-update

> Status: Accepted 2026-10-30.

An administrator with `agents.update` may request the server's current AgentHall build for one
agent or a pool. The desired version is returned by heartbeat only to the matching agent and only
with a same-server `/download/Agenthall-*` URL and SHA-256. The server prevents a requested agent
from claiming another job; a busy agent finishes first.

The agent downloads beside its executable, verifies the digest, and starts a detached copy of its
old binary to swap the files after exit. That helper runs the new binary's `version` command before
leaving it for systemd, SCM or launchd to restart; a failed start restores `.old`. Automatic
updates, external URLs and downgrades are outside this feature.
