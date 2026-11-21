#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Restarts the container on the image recorded by docker-deploy.sh before the failed deploy.
# Called from the deployment job's on.failure hook.
set -euo pipefail

NAME="${CONTAINER_NAME:-app}"
PORT="${HOST_PORT:-8080}"
STATE_FILE="/var/lib/ci-deploy/$NAME.previous"

if [ ! -s "$STATE_FILE" ]; then
  echo "##mz[task.logissue type=error]no previous image recorded for $NAME; nothing to roll back to"
  exit 1
fi

prev="$(cat "$STATE_FILE")"
docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" --restart unless-stopped -p "$PORT:8080" "$prev"
echo "##mz[task.logissue type=warning]rolled back $NAME to $prev"
