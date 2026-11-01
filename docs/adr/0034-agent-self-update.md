# ADR 0034: Dashboard-requested, same-server agent self-update

> Status: Accepted 2026-10-30.

An administrator with `agents.update` may request the server's current AgentHall build for one
agent or a pool. The desired version is returned by heartbeat only to the matching agent and only
with a same-server `/download/agenthall-client-*` URL and SHA-256. The server prevents a requested agent
from claiming another job; a busy agent finishes first.

Only an idle agent updates. It downloads to `<exe>.new`, verifies the digest, checks that the new
binary's `version` command prints the offered version, renames the running file to `<exe>.old` and
the new one into place, and exits with code 4 for systemd, SCM recovery or launchd to restart it.
Any failure removes `.new`, keeps the old binary running and is reported on the next heartbeat;
the restarted agent reports its new version, and removes `.old` at start. The swap runs in the
agent's own process, since a service manager kills a detached helper with the service. Automatic
updates, external URLs and downgrades are outside this feature.

Release files and the offer rule are described in [agents.md](../agents.md#building-and-publishing-agent-binaries).
The server offers the version in `<file>.version` beside each binary, or its own version without
that file. An update is requested only for an agent whose version is older, comparing leading dotted
numbers, with `dev` older than any numbered version. The check runs at the request, not at each heartbeat. The pool request answers `202` with `{agents}`,
the count it queued. The `.old` file is removed at the agent's next start. The installers also
upgrade a host that runs the pre-rename `ci-agent` service ([ADR 0032](0032-product-name-agenthall.md)).
