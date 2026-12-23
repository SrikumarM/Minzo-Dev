#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Draws the Guide's Mermaid charts again: scripts/charts.sh
#
# Run it after a chart in a Guide page changes; TestChartsDrawn (internal/server/guide) fails until
# then. The pages in docs/ are streamed into the Playwright image of the @playwright/test pin, which
# installs the pinned mermaid and writes a light and a dark SVG of each chart (scripts/charts.mjs).
# They replace docs/charts/, which package docs embeds. The SVGs are made from the pages, so unlike
# the pages they have no copy in the repository's docs/. Nothing is installed in the working tree.
set -euo pipefail
export MSYS_NO_PATHCONV=1 # stops Git Bash from rewriting container paths such as /work

mermaid=11.17.2
root="$(cd "$(dirname "$0")/.." && pwd)"
pw="$(sed -n 's/.*"@playwright\/test": *"\([0-9.]*\)".*/\1/p' "$root/web/package.json")"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

tar -C "$root" --exclude=docs/charts -cf - docs scripts/charts.mjs |
	docker run --rm -i "mcr.microsoft.com/playwright:v$pw-noble" sh -c '
		mkdir -p /work && tar -xf - -C /work && cd /work || exit 125
		npm install --no-save --no-audit --no-fund --ignore-scripts "mermaid@$1" "playwright-core@$2" 1>&2 || exit 125
		MERMAID=node_modules/mermaid node scripts/charts.mjs docs charts 1>&2 && tar -cf - charts' sh "$mermaid" "$pw" |
	tar -xf - -C "$tmp"

mkdir -p "$root/docs/charts" && rm -f "$root"/docs/charts/*.svg && cp "$tmp"/charts/*.svg "$root/docs/charts/"
echo "charts: $(ls "$root/docs/charts" | wc -l) files in docs/charts" >&2
