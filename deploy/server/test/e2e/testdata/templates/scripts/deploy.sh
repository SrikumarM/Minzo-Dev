#!/usr/bin/env bash
#
# Stand-in for scripts/linux/docker-deploy.sh of examples/templates-repo that needs no Docker
# daemon. deploy.env, published with the image reference, names the agent whose deploy fails
# (FAIL_ON) and the one whose deploy holds until the scenario kills its container (HOLD_ON).
# Usage: deploy.sh <image-ref folder> <agent name>
# Env:   REGISTRY_TOKEN (secret, mapped explicitly in the pipeline step)
set -euo pipefail

ref="$1"
agent="$2"
FAIL_ON=
HOLD_ON=
. "$ref/deploy.env"

echo "deploying $(cat "$ref/image.txt") to $agent"
echo "registry token: $REGISTRY_TOKEN"
if [ "$HOLD_ON" = "$agent" ]; then
  echo "e2e: holding"
  sleep 600
fi
if [ "$FAIL_ON" = "$agent" ]; then
  echo "##mz[task.logissue type=error]deploy to $agent failed"
  exit 1
fi
echo "deployed to $agent"
