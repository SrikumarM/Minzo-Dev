#!/usr/bin/env bash
#
# Stand-in for scripts/linux/docker-rollback.sh of examples/templates-repo: the on.failure hook of
# a failed rolling deploy runs it on the agent that failed.
# Usage: rollback.sh <agent name>
set -euo pipefail

echo "rolled back $1"
