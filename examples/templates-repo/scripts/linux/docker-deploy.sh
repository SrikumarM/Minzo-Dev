#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Replaces the running container with the image named in an image-ref file, then
# health-checks it. Records the previous image for docker-rollback.sh.
# Usage: docker-deploy.sh <path-to-image.txt>
# Env:   REGISTRY_TOKEN (secret, mapped explicitly in the pipeline step)
#        CONTAINER_NAME (default: app), HOST_PORT (default: 8080), REGISTRY (default: registry.internal)
set -euo pipefail

IMAGE_FILE="${1:?usage: docker-deploy.sh <image.txt>}"
IMAGE="$(cat "$IMAGE_FILE")"
NAME="${CONTAINER_NAME:-app}"
PORT="${HOST_PORT:-8080}"
REGISTRY="${REGISTRY:-registry.internal}"
STATE_DIR=/var/lib/ci-deploy

mkdir -p "$STATE_DIR"
echo "$REGISTRY_TOKEN" | docker login "$REGISTRY" -u ci --password-stdin
docker pull "$IMAGE"

prev="$(docker inspect --format '{{.Config.Image}}' "$NAME" 2>/dev/null || true)"
if [ -n "$prev" ]; then
  echo "$prev" > "$STATE_DIR/$NAME.previous"
fi

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" --restart unless-stopped -p "$PORT:8080" "$IMAGE"

for _ in $(seq 1 20); do
  if curl -fsS "http://localhost:$PORT/health" >/dev/null; then
    echo "Deployed $IMAGE"
    exit 0
  fi
  sleep 3
done

echo "##mz[task.logissue type=error]health check failed for $IMAGE"
exit 1
