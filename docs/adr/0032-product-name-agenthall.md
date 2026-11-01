# ADR 0032: AgentHall is the product name

> Status: Accepted 2026-10-30.

## Decision

The product is **AgentHall**. User-facing prose and the web wordmark use that spelling. Released
programs are `agenthall-client`, `agenthall-server` and `agenthall-migrate`; service, account, image and
configuration-directory identifiers that must be lower case use `agenthall`.

The existing compatibility surface is not renamed: `CI_*` environment settings, `##ci[` logging
commands, `ci.agent` container labels and the Go module path `github.com/batikair/pipelines` stay
unchanged. The server continues to answer the former `ci-agent-*` download names, and an upgraded
agent falls back to its former `ci-agent` configuration directory when no AgentHall configuration
exists.

The first named release is 1.0.0. Build scripts may override that version and stamp the same value
into the CLI output and Windows VERSIONINFO resource.

## Consequences

Existing agents can use their old registration after a binary upgrade. Operators reinstall the
service once to move its operating-system service name to `agenthall`; pipeline YAML and existing
server environment files need no compatibility edit.
