# Diagram images

PNG copies of every Mermaid diagram in [flowcharts.md](../flowcharts.md) and
[flowcharts-detailed.md](../flowcharts-detailed.md). The Mermaid source in those two files is the
master. The PNGs are made from it and are kept in the repository so they can be opened or pasted
anywhere without a Mermaid renderer.

On 2026-12-15, 2026-12-17 and 2026-12-22 the sources of these charts changed and their PNGs were not made again
yet, so the PNG shows an older state: flowcharts 4, 5, 6 and 8; detailed 1, 3, 4a, 4b, 7a, 7b, 9a, 10a, 11, 14a, 14b,
14c, 15b, 15c and 16b. Read the Mermaid source for these until the next `png` run ([Regenerate](#regenerate)).

| Image | Title | Mermaid source |
|---|---|---|
| [flowcharts-01-big-picture.png](flowcharts-01-big-picture.png) | 1. The big picture | [flowcharts.md](../flowcharts.md#1-the-big-picture) |
| [flowcharts-02-push-to-run.png](flowcharts-02-push-to-run.png) | 2. From a push to a finished run | [flowcharts.md](../flowcharts.md#2-from-a-push-to-a-finished-run) |
| [flowcharts-03-agent-life.png](flowcharts-03-agent-life.png) | 3. The agent's life | [flowcharts.md](../flowcharts.md#3-the-agents-life) |
| [flowcharts-04-deployment-gates.png](flowcharts-04-deployment-gates.png) | 4. Gates before a deployment | [flowcharts.md](../flowcharts.md#4-gates-before-a-deployment) |
| [flowcharts-05-rerun-retention.png](flowcharts-05-rerun-retention.png) | 5. Rerun and retention | [flowcharts.md](../flowcharts.md#5-rerun-and-retention) |
| [flowcharts-06-who-may-do-what.png](flowcharts-06-who-may-do-what.png) | 6. Who may do what | [flowcharts.md](../flowcharts.md#6-who-may-do-what) |
| [flowcharts-07-audit-chain.png](flowcharts-07-audit-chain.png) | 7. The audit log's hash chain | [flowcharts.md](../flowcharts.md#7-the-audit-logs-hash-chain) |
| [flowcharts-08-web-ui-map.png](flowcharts-08-web-ui-map.png) | 8. Where things are in the web UI | [flowcharts.md](../flowcharts.md#8-where-things-are-in-the-web-ui) |
| [flowcharts-09-creating-a-pipeline.png](flowcharts-09-creating-a-pipeline.png) | 9. Creating a pipeline | [flowcharts.md](../flowcharts.md#9-creating-a-pipeline) |
| [flowcharts-detailed-01-component-map.png](flowcharts-detailed-01-component-map.png) | 1. Component and data-flow map | [flowcharts-detailed.md](../flowcharts-detailed.md#1-component-and-data-flow-map) |
| [flowcharts-detailed-02a-trigger-intake.png](flowcharts-detailed-02a-trigger-intake.png) | 2a. Trigger intake: webhook and poller | [flowcharts-detailed.md](../flowcharts-detailed.md#2a-trigger-intake-webhook-and-poller) |
| [flowcharts-detailed-02b-trigger-matching.png](flowcharts-detailed-02b-trigger-matching.png) | 2b. Trigger queue worker matching | [flowcharts-detailed.md](../flowcharts-detailed.md#2b-trigger-queue-worker-matching) |
| [flowcharts-detailed-02c-schedules.png](flowcharts-detailed-02c-schedules.png) | 2c. Schedules | [flowcharts-detailed.md](../flowcharts-detailed.md#2c-schedules) |
| [flowcharts-detailed-02d-finished-runs.png](flowcharts-detailed-02d-finished-runs.png) | 2d. Finished runs and resource triggers | [flowcharts-detailed.md](../flowcharts-detailed.md#2d-finished-runs-and-resource-triggers) |
| [flowcharts-detailed-02e-manual-runs.png](flowcharts-detailed-02e-manual-runs.png) | 2e. Manual runs | [flowcharts-detailed.md](../flowcharts-detailed.md#2e-manual-runs) |
| [flowcharts-detailed-03-compile-pipeline.png](flowcharts-detailed-03-compile-pipeline.png) | 3. Compile pipeline | [flowcharts-detailed.md](../flowcharts-detailed.md#3-compile-pipeline) |
| [flowcharts-detailed-04a-scheduler-leader.png](flowcharts-detailed-04a-scheduler-leader.png) | 4a. Scheduler leader and reconcile loop | [flowcharts-detailed.md](../flowcharts-detailed.md#4a-scheduler-leader-and-reconcile-loop) |
| [flowcharts-detailed-04b-scheduler-stages-jobs.png](flowcharts-detailed-04b-scheduler-stages-jobs.png) | 4b. Scheduler stages, jobs and dispatches | [flowcharts-detailed.md](../flowcharts-detailed.md#4b-scheduler-stages-jobs-and-dispatches) |
| [flowcharts-detailed-04c-run-states.png](flowcharts-detailed-04c-run-states.png) | 4c. Run states | [flowcharts-detailed.md](../flowcharts-detailed.md#4c-run-states) |
| [flowcharts-detailed-04d-stage-states.png](flowcharts-detailed-04d-stage-states.png) | 4d. Stage states | [flowcharts-detailed.md](../flowcharts-detailed.md#4d-stage-states) |
| [flowcharts-detailed-04e-dispatch-states.png](flowcharts-detailed-04e-dispatch-states.png) | 4e. Dispatch states | [flowcharts-detailed.md](../flowcharts-detailed.md#4e-dispatch-states) |
| [flowcharts-detailed-05a-agent-register-claim.png](flowcharts-detailed-05a-agent-register-claim.png) | 5a. Agent protocol: register, heartbeat and claim | [flowcharts-detailed.md](../flowcharts-detailed.md#5a-agent-protocol-register-heartbeat-and-claim) |
| [flowcharts-detailed-05b-agent-running-a-job.png](flowcharts-detailed-05b-agent-running-a-job.png) | 5b. Agent protocol: running a job | [flowcharts-detailed.md](../flowcharts-detailed.md#5b-agent-protocol-running-a-job) |
| [flowcharts-detailed-05c-agent-artifacts-cache.png](flowcharts-detailed-05c-agent-artifacts-cache.png) | 5c. Agent protocol: artifacts and cache | [flowcharts-detailed.md](../flowcharts-detailed.md#5c-agent-protocol-artifacts-and-cache) |
| [flowcharts-detailed-06a-agent-job-execution.png](flowcharts-detailed-06a-agent-job-execution.png) | 6a. Job execution inside the agent | [flowcharts-detailed.md](../flowcharts-detailed.md#6a-job-execution-inside-the-agent) |
| [flowcharts-detailed-06b-agent-steps-logging.png](flowcharts-detailed-06b-agent-steps-logging.png) | 6b. Steps, logging commands and masking | [flowcharts-detailed.md](../flowcharts-detailed.md#6b-steps-logging-commands-and-masking) |
| [flowcharts-detailed-07a-deployment-gate.png](flowcharts-detailed-07a-deployment-gate.png) | 7a. Deployment: the stage gate | [flowcharts-detailed.md](../flowcharts-detailed.md#7a-deployment-the-stage-gate) |
| [flowcharts-detailed-07b-deployment-batches-loss-redeploy.png](flowcharts-detailed-07b-deployment-batches-loss-redeploy.png) | 7b. Deployment: batches, agent loss and redeploy (the PNG still shows the redeploy part, removed on 2026-12-09) | [flowcharts-detailed.md](../flowcharts-detailed.md#7b-deployment-batches-agent-loss-and-redeploy) |
| [flowcharts-detailed-08-attempts-rerun.png](flowcharts-detailed-08-attempts-rerun.png) | 8. Attempts and rerun | [flowcharts-detailed.md](../flowcharts-detailed.md#8-attempts-and-rerun) |
| [flowcharts-detailed-09a-retention-leases-pruner.png](flowcharts-detailed-09a-retention-leases-pruner.png) | 9a. Retention: leases and the pruner | [flowcharts-detailed.md](../flowcharts-detailed.md#9a-retention-leases-and-the-pruner) |
| [flowcharts-detailed-09b-artifacts-publish.png](flowcharts-detailed-09b-artifacts-publish.png) | 9b. Artifacts: publish | [flowcharts-detailed.md](../flowcharts-detailed.md#9b-artifacts-publish) |
| [flowcharts-detailed-09c-artifacts-resolve.png](flowcharts-detailed-09c-artifacts-resolve.png) | 9c. Artifacts: resolve | [flowcharts-detailed.md](../flowcharts-detailed.md#9c-artifacts-resolve) |
| [flowcharts-detailed-10a-authorization-gates.png](flowcharts-detailed-10a-authorization-gates.png) | 10a. Authorization: gates of a request | [flowcharts-detailed.md](../flowcharts-detailed.md#10a-authorization-gates-of-a-request) |
| [flowcharts-detailed-10b-authorization-access-guards.png](flowcharts-detailed-10b-authorization-access-guards.png) | 10b. Authorization: item access and guards | [flowcharts-detailed.md](../flowcharts-detailed.md#10b-authorization-item-access-and-guards) |
| [flowcharts-detailed-10c-authorization-rbac-version.png](flowcharts-detailed-10c-authorization-rbac-version.png) | 10c. Authorization: role matrix across replicas | [flowcharts-detailed.md](../flowcharts-detailed.md#10c-authorization-role-matrix-across-replicas) |
| [flowcharts-detailed-11-registration-tokens-robots.png](flowcharts-detailed-11-registration-tokens-robots.png) | 11. Registration tokens (image not yet regenerated for the token merge) | [flowcharts-detailed.md](../flowcharts-detailed.md#11-registration-tokens) |
| [flowcharts-detailed-12-audit-chain.png](flowcharts-detailed-12-audit-chain.png) | 12. Audit chain | [flowcharts-detailed.md](../flowcharts-detailed.md#12-audit-chain) |
| [flowcharts-detailed-13-status-reporting.png](flowcharts-detailed-13-status-reporting.png) | 13. Status reporting | [flowcharts-detailed.md](../flowcharts-detailed.md#13-status-reporting) |
| [flowcharts-detailed-14a-web-route-map.png](flowcharts-detailed-14a-web-route-map.png) | 14a. Web UI: route map | [flowcharts-detailed.md](../flowcharts-detailed.md#14a-web-ui-route-map) |
| [flowcharts-detailed-14b-web-screens-api.png](flowcharts-detailed-14b-web-screens-api.png) | 14b. Web UI: screens and API calls | [flowcharts-detailed.md](../flowcharts-detailed.md#14b-web-ui-screens-and-api-calls) |
| [flowcharts-detailed-14c-web-polling-sse.png](flowcharts-detailed-14c-web-polling-sse.png) | 14c. Web UI: polling and log stream | [flowcharts-detailed.md](../flowcharts-detailed.md#14c-web-ui-polling-and-log-stream) |
| [flowcharts-detailed-14d-web-new-pipeline-wizard.png](flowcharts-detailed-14d-web-new-pipeline-wizard.png) | 14d. Web UI: new pipeline wizard | [flowcharts-detailed.md](../flowcharts-detailed.md#14d-web-ui-new-pipeline-wizard) |
| [flowcharts-detailed-15a-data-model-runs.png](flowcharts-detailed-15a-data-model-runs.png) | 15a. Data model: pipelines and runs | [flowcharts-detailed.md](../flowcharts-detailed.md#15a-data-model-pipelines-and-runs) |
| [flowcharts-detailed-15b-data-model-agents-envs.png](flowcharts-detailed-15b-data-model-agents-envs.png) | 15b. Data model: agents, environments and gates | [flowcharts-detailed.md](../flowcharts-detailed.md#15b-data-model-agents-environments-and-gates) |
| [flowcharts-detailed-15c-data-model-access-audit.png](flowcharts-detailed-15c-data-model-access-audit.png) | 15c. Data model: access, library and audit | [flowcharts-detailed.md](../flowcharts-detailed.md#15c-data-model-access-library-and-audit) |
| [flowcharts-detailed-16a-topology-single-host.png](flowcharts-detailed-16a-topology-single-host.png) | 16a. Topology: single host | [flowcharts-detailed.md](../flowcharts-detailed.md#16a-topology-single-host) |
| [flowcharts-detailed-16b-topology-replicas.png](flowcharts-detailed-16b-topology-replicas.png) | 16b. Topology: several replicas | [flowcharts-detailed.md](../flowcharts-detailed.md#16b-topology-several-replicas) |

## Regenerate

The generator is a pair of throwaway files in `bin/mermaid-check/`, which is gitignored. It needs
no host Node. It runs in the Playwright image that `scripts/web.sh` pins (the `@playwright/test`
version in `web/package.json`, Chromium included). Like `scripts/web.sh` and `scripts/dev.sh`, it
streams the files in with `tar`, because Docker Desktop may not share the repository drive, and
streams the result back. `mermaid@11`, `playwright-core` and `sharp` are installed inside the
container into a named volume, so no `package.json` or lockfile of the repository changes.

The script reads the `PNG:` line under each heading of the two markdown files to name each image.
It calls `mermaid.parse` and `mermaid.render` on every diagram (a failure gives a non-zero exit),
screenshots each one at device scale factor 2 on a white background, and shrinks the PNG with a
palette.

```sh
mkdir -p bin/mermaid-check
# 1. save run.sh and render.mjs from the two listings below into bin/mermaid-check/
# 2. the package.json the container needs
printf '{"name":"mermaid-check","private":true,"type":"module"}\n' > bin/mermaid-check/package.json
chmod +x bin/mermaid-check/run.sh
bin/mermaid-check/run.sh check   # parse and render every diagram, write nothing
bin/mermaid-check/run.sh png     # write docs/diagrams/*.png
```

If you change a diagram, change its Mermaid block, run `check`, then `png`, and commit both.

`bin/mermaid-check/run.sh`:

```sh
#!/usr/bin/env bash
# Throwaway: streams the docs and render.mjs into the Playwright image, renders, streams PNGs back.
# usage: run.sh check|png
set -euo pipefail
export MSYS_NO_PATHCONV=1
root="$(cd "$(dirname "$0")/../.." && pwd)"
img=mcr.microsoft.com/playwright:v1.63.0-noble
mode="${1:-check}"
tar -C "$root" -cf - docs/flowcharts.md docs/flowcharts-detailed.md bin/mermaid-check/render.mjs bin/mermaid-check/package.json |
	docker run --rm -i -e SCALE="${SCALE:-2}" -v mermaid-check-nm:/repo/bin/mermaid-check/node_modules "$img" sh -c '
		mkdir -p /repo && tar -xf - -C /repo && cd /repo/bin/mermaid-check || exit 125
		if [ ! -d node_modules/mermaid ]; then npm install --no-audit --no-fund mermaid@11 playwright-core@1.63.0 sharp 1>&2 || exit 125; fi
		node render.mjs '"$mode"' 1>&2; rc=$?
		mkdir -p docs/diagrams; cd /repo
		tar -cf - docs/diagrams bin/mermaid-check/out 2>/dev/null
		exit $rc' |
	tar -xf - -C "$root"
```

`bin/mermaid-check/render.mjs`:

```js
// Throwaway: renders every mermaid block of the docs and writes PNGs. Not part of the repo.
// usage: node render.mjs check|png [file.md ...]
import fs from 'node:fs';
import path from 'node:path';
import { chromium } from 'playwright-core';
import sharp from 'sharp';

const mode = process.argv[2] || 'check';
const files = process.argv.slice(3).length ? process.argv.slice(3) : ['docs/flowcharts.md', 'docs/flowcharts-detailed.md'];
const root = '/repo';
const scale = Number(process.env.SCALE || 2);
const outDir = path.join(root, 'docs', 'diagrams');
const svgDir = path.join(root, 'bin', 'mermaid-check', 'out');
fs.mkdirSync(svgDir, { recursive: true });
if (mode === 'png') fs.mkdirSync(outDir, { recursive: true });

function extract(file) {
  const lines = fs.readFileSync(path.join(root, file), 'utf8').split('\n');
  const found = [];
  let png = null;
  let heading = '';
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    if (/^#{1,3} /.test(l)) { heading = l.replace(/^#+ /, ''); png = null; }
    const m = l.match(/^PNG: \[([^\]]+)\]\(diagrams\/([^)]+)\)/);
    if (m) png = m[2];
    if (l.startsWith('```mermaid')) {
      const start = i + 1;
      let j = start;
      while (!lines[j].startsWith('```')) j++;
      found.push({ file, line: start, heading, png, text: lines.slice(start, j).join('\n') });
      i = j;
    }
  }
  return found;
}

const browser = await chromium.launch({ args: ['--no-sandbox'] });
const ctx = await browser.newContext({ deviceScaleFactor: scale, viewport: { width: 1600, height: 1200 } });
const page = await ctx.newPage();
await page.setContent('<html><body style="margin:0;background:#fff"><div id="host" style="display:inline-block;padding:16px;background:#fff"></div></body></html>');
await page.addScriptTag({ path: path.join(root, 'bin/mermaid-check/node_modules/mermaid/dist/mermaid.min.js') });
await page.evaluate(() => {
  mermaid.initialize({ startOnLoad: false, theme: 'default', securityLevel: 'loose', maxTextSize: 500000,
    flowchart: { useMaxWidth: false, htmlLabels: true, nodeSpacing: 40, rankSpacing: 50 },
    sequence: { useMaxWidth: false, wrap: true, width: 190 }, er: { useMaxWidth: false }, state: { useMaxWidth: false },
    themeVariables: { fontFamily: 'Arial, Helvetica, sans-serif', fontSize: '15px' } });
});

let total = 0, failed = 0;
const report = [];
for (const f of files) {
  for (const d of extract(f)) {
    total++;
    const id = `d${total}`;
    const label = `${d.file}:${d.line} ${d.heading}`;
    const res = await page.evaluate(async ({ id, text }) => {
      try {
        await mermaid.parse(text);
        const { svg } = await mermaid.render(id, text);
        const host = document.getElementById('host');
        host.innerHTML = svg;
        const s = host.querySelector('svg');
        const r = s.getBoundingClientRect();
        if (!r.width) return { ok: false, err: 'empty svg' };
        return { ok: true, w: Math.ceil(r.width), h: Math.ceil(r.height), svg };
      } catch (e) { return { ok: false, err: String(e && e.message || e).slice(0, 400) }; }
    }, { id, text: d.text });
    if (!res.ok) { failed++; report.push(`FAIL ${label}\n   ${res.err.replace(/\n/g, '\n   ')}`); continue; }
    const nodes = (d.text.match(/\[|\{|\(\[|\[\(/g) || []).length;
    let info = `ok   ${label} ${res.w}x${res.h}`;
    fs.writeFileSync(path.join(svgDir, (d.png || `d${total}.png`).replace(/\.png$/, '.svg')), res.svg);
    if (mode === 'png') {
      if (!d.png) { failed++; report.push(`FAIL ${label}: no PNG line`); continue; }
      await page.setViewportSize({ width: Math.min(res.w + 60, 12000), height: Math.min(res.h + 60, 12000) });
      const out = path.join(outDir, d.png);
      try {
        await page.locator('#host').screenshot({ path: out, type: 'png' });
        const buf = await sharp(out).png({ palette: true, quality: 95, effort: 10, compressionLevel: 9 }).toBuffer();
        fs.writeFileSync(out, buf);
        info += ` -> ${d.png} ${(fs.statSync(out).size / 1024).toFixed(0)} KB`;
      } catch (e) { failed++; info = `FAIL shot ${label}: ${String(e.message).slice(0, 200)}`; }
    }
    report.push(info);
  }
}
console.log(report.join('\n'));
console.log(`\n${total} diagrams, ${failed} failed`);
await browser.close();
process.exit(failed ? 1 : 0);
```
