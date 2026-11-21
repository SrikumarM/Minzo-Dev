# ADR 0041: Agent downloads page and the files `/download/` serves

> Status: Accepted 2026-11-01.

A signed-in user who holds `agents.view` can open **Downloads** (Agents group of the sidebar,
`/agents/downloads`) to fetch the agent packages the server holds and to copy the install commands.

**Files.** `/download/{name}` serves a fixed allowlist, `api.AgentFiles`, from the agents folder
(`MZ_AGENT_DIR`): the two binaries, `agenthall-client-linux-amd64.tar.gz`, `install-agent.sh`,
`install-agent.ps1` and the `ci-agent-*` aliases of the binaries ([ADR 0032](0032-product-name-agenthall.md)).
Any other name, including a path, is `404`. The route stays unauthenticated, as a new machine
holds no credential yet, and every served file has a `<name>.sha256`. The scripts and the package
are not secret: they hold no token and no server address.

**Listing.** `GET /api/agent-packages` (permission `agents.view`) lists the allowlisted files that
exist as `name`, `os`, `arch`, `version`, `size` and `sha256`, plus `serverUrl`, the configured
`MZ_PUBLIC_URL` or empty. The page then uses its own origin in the install commands. A binary's version is
its `.version` sidecar, else the server's version, as for self-update ([ADR 0034](0034-agent-self-update.md));
the Linux package takes the Linux binary's version; the scripts have none. The SHA-256 is computed
by the server and kept per file until its size or modification time changes, so a replaced file
is reported correctly with no restart. The sidecar `.sha256` of `build-agents.sh` is not read: the
server hashes the file it serves, so the value shown is the value a download has. No new
permission: the screen is judged by `agents.view`, which the catalogue files under Pools and agents, so
the sidebar item carries its permission (`perm`) and no catalogue entry is added.

**Packaging.** The server image copies the `agents/` folder of `deploy/server`. `build-agents.sh`
writes the binaries, sidecars and the package into `deploy/client`; the operator copies those and
`install-agent.sh` / `install-agent.ps1` into `agents/` (the image build context cannot reach
`deploy/client`). A file that is missing is not listed ([TD-270](../tech-debt.md#register)).

**Alternatives.** Scanning the folder for any file was rejected: it would publish whatever lands
there. A separate `downloads.view` permission was rejected as a second switch for the same people.
