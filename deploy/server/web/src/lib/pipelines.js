// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Pipelines screen and the pipeline page (plan R59-R70): the Recent order,
// the All tree of folders, the folder picker's paths, a run's title and the pass rate.

const byName = (a, b) => a.name.localeCompare(b.name);

// folderTree is the All tab's tree of the folder records and the pipelines the caller sees:
// {folders: [{name, path, record, folders, pipelines}], pipelines} from the root, each level sorted
// by name. A folder shows when a record or a pipeline uses it, with each parent added once, so an
// empty record shows too (R61, R75, ADR 0025). Paths merge without regard to case and the first
// spelling found wins, records before pipelines; record marks a node a folder record backs.
export function folderTree(pipelines, records = []) {
  const root = { name: '', path: '', record: false, folders: [], pipelines: [] };
  const index = new Map([['', root]]);
  const node = (path) => {
    const key = path.toLowerCase();
    if (!index.has(key)) {
      const at = path.lastIndexOf('/');
      const parent = node(at < 0 ? '' : path.slice(0, at));
      const name = path.slice(at + 1);
      const n = { name, path: parent.path ? `${parent.path}/${name}` : name, record: false, folders: [], pipelines: [] };
      parent.folders.push(n);
      index.set(key, n);
    }
    return index.get(key);
  };
  for (const r of records) node(r.path).record = true;
  for (const p of pipelines) node(p.folder).pipelines.push(p);
  for (const n of index.values()) n.folders.sort(byName), n.pipelines.sort(byName);
  return root;
}

// recent is the Recent tab: the pipelines that have runs, newest run first (R60).
export const recent = (pipelines) =>
  pipelines.filter((p) => p.lastRun).sort((a, b) => Date.parse(b.lastRun.createdAt) - Date.parse(a.lastRun.createdAt) || byName(a, b));

// folderPaths lists every folder of the records and the pipelines, each parent once, sorted, for the
// folder picker (R63).
export function folderPaths(pipelines, records = []) {
  const out = [];
  const walk = (n) => n.folders.forEach((f) => (out.push(f.path), walk(f)));
  walk(folderTree(pipelines, records));
  return out.sort();
}

// runTitle is a run as lists name it: "build number • commit message", or the build number alone
// when the run stores no message (R66, AE17).
export const runTitle = (run) => (run.sourceMessage ? `${run.buildNumber} • ${run.sourceMessage}` : run.buildNumber);

// passRate is Succeeded and SucceededWithIssues over completed runs as a whole percent, or null
// with no completed run (R70).
export const passRate = (a) => (a.completed ? `${Math.round((100 * (a.succeeded + a.succeededWithIssues)) / a.completed)}%` : null);

// triggerLabel is the phrase before the requester in a run's trigger line, by the run's reason
// (ADR 0026): "Manually run by", "Individual CI for"... An unknown reason is shown as it is.
const TRIGGER = {
  IndividualCI: 'Individual CI for',
  BatchedCI: 'Batched CI for',
  Manual: 'Manually run by',
  PullRequest: 'Pull request by',
  Schedule: 'Scheduled',
  ResourceTrigger: 'Resource trigger',
  Redeploy: 'Redeploy by',
};
export const triggerLabel = (reason) => TRIGGER[reason] ?? reason ?? '';

// initials is one or two capital letters of a name ("Alice Developer" is "AD", "dev.tan" is "DT").
export function initials(name) {
  const words = String(name ?? '').split(/[\s._-]+/).filter(Boolean);
  if (!words.length) return '?';
  return (words.length > 1 ? words[0][0] + words[1][0] : words[0].slice(0, 2)).toUpperCase();
}

// avatarTone picks a stable tone for a name: the same name always gets the same one.
const TONES = ['live', 'ok', 'wait', 'warn', 'bad', 'idle'];
export function avatarTone(name) {
  let h = 0;
  for (const c of String(name ?? '').toLowerCase()) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return TONES[h % TONES.length];
}

// triggerGlyph names the glyph before a run's trigger label (ui/PipeGlyph.jsx), by the run reason.
const TRIGGER_GLYPH = { Manual: 'user', Schedule: 'clock', PullRequest: 'pr', Redeploy: 'user' };
export const triggerGlyph = (reason) => TRIGGER_GLYPH[reason] ?? 'zap';

// requesterOf is who a run is shown as requested for: the host user of a CI run, else who queued it.
export const requesterOf = (run) => run.requestedFor || run.requestedBy || '';

// shortSha is the first 8 characters of a commit, as run rows show it.
export const shortSha = (sha) => String(sha ?? '').slice(0, 8);

// starFirst splits the Recent tab: the starred pipelines first (newest run first, those without a
// run after them by name), then the other pipelines that have runs, newest first. favourite(p)
// says whether the caller starred p, so a toggle not yet confirmed by the server counts.
export function starFirst(pipelines, favourite = (p) => p.favourite) {
  const stars = pipelines.filter(favourite);
  const withRun = recent(stars);
  const without = stars.filter((p) => !p.lastRun).sort(byName);
  return { starred: [...withRun, ...without], others: recent(pipelines.filter((p) => !favourite(p))) };
}

// RUN_FILTERS are the Runs filters in the order the bar shows them, with the query parameter each sends.
const RUN_FILTERS = ['q', 'state', 'repository', 'requestedFor', 'branch'];

// filterQuery is the "&q=..&state=.." tail of GET /api/runs for the filters set; blank ones are left out.
export function filterQuery(filters) {
  return RUN_FILTERS.map((k) => [k, String(filters[k] ?? '').trim()])
    .filter(([, v]) => v)
    .map(([k, v]) => `&${k}=${encodeURIComponent(v)}`)
    .join('');
}

// filtersFromSearch reads the filters out of a page's query string ("?tab=runs&state=failed"), so a
// reload, a shared link and the Back button bring them back; other parameters are ignored.
export function filtersFromSearch(search) {
  const params = new URLSearchParams(search);
  return Object.fromEntries(RUN_FILTERS.filter((k) => params.get(k)).map((k) => [k, params.get(k)]));
}

// searchWithFilters is search with the run filters replaced by filters (blank ones left out) and every
// other parameter, such as tab, kept in its place.
export function searchWithFilters(search, filters) {
  const params = new URLSearchParams(search);
  for (const k of RUN_FILTERS) {
    const v = String(filters[k] ?? '').trim();
    if (v) params.set(k, v);
    else params.delete(k);
  }
  const out = params.toString();
  return out ? '?' + out : '';
}

// activeFilters counts the filters that are set.
export const activeFilters = (filters) => RUN_FILTERS.filter((k) => String(filters[k] ?? '').trim()).length;

// myPin finds the caller's own pin among the leases of a run (GET /api/runs/{id}/leases): a pin the
// caller made, which they may release. me is GET /api/me; the lease names its creator by createdByUserId,
// since display names are not unique.
export const myPin = (leases, me) => leases.items.find((l) => l.kind === 'pin' && l.id != null && l.releasable && l.createdByUserId === me.id) ?? null;

// keepPending is the star flips a poll leaves in place: those of a pipeline with a call in flight
// (inFlight maps its id to the number of calls not answered yet). The others are the server's now.
export const keepPending = (flips, inFlight) => Object.fromEntries(Object.entries(flips).filter(([id]) => (inFlight.get(Number(id)) ?? 0) > 0));

const count = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
const names = (xs) => xs.join(', ');

// deletionItems are the sentences of what a pipeline's force delete destroys, from its delete
// preview, each left out when its count is zero; size reads a byte count.
export function deletionItems(d, size) {
  return [
    `${count(d.runs, 'run')} with their logs and test results`,
    d.artifacts > 0 && `${count(d.artifacts, 'artifact')} (${size(d.artifactBytes)})`,
    d.deployments.length > 0 &&
      `Deployment history in ${d.deployments.length === 1 ? 'environment' : 'environments'} ${names(d.deployments.map((e) => e.environment))}: ${d.deployments.length === 1 ? 'it' : 'they'} will show no deployment from this pipeline`,
    d.retainedRuns > 0 && `${count(d.retainedRuns, 'retained run')} ${d.retainedRuns === 1 ? 'loses its pin' : 'lose their pins'}`,
    d.downstreamPipelines.length > 0 &&
      `Downstream ${d.downstreamPipelines.length === 1 ? 'pipeline' : 'pipelines'} ${names(d.downstreamPipelines.map((x) => x.name))} can no longer redeploy runs that used its artifacts`,
  ].filter(Boolean);
}

// pipelineDeletionBlocker says what keeps a pipeline's force delete from running and what to do,
// from its delete preview, or '' when nothing does.
export function pipelineDeletionBlocker(d) {
  const n = (k, one, many) => (k === 1 ? one : many);
  return [
    d.activeRuns > 0 &&
      `${n(d.activeRuns, '1 run of this pipeline has', `${d.activeRuns} runs of this pipeline have`)} not finished. Cancel ${n(d.activeRuns, 'it or wait until it finishes', 'them or wait until they finish')}, then delete the pipeline.`,
    d.downstreamActive > 0 &&
      `${n(d.downstreamActive, '1 run', `${d.downstreamActive} runs`)} of other pipelines still ${n(d.downstreamActive, 'reads', 'read')} its artifacts (unfinished, or a redeploy source). Wait until ${n(d.downstreamActive, 'it finishes', 'they finish')}, or delete their redeploy runs first.`,
    d.finishing > 0 && 'A run of this pipeline has just finished. Try again in a moment.',
  ]
    .filter(Boolean)
    .join(' ');
}

// poolDeletionItems are the sentences of what deleting a pool destroys or changes, from its delete
// preview, each left out when its count is zero.
export function poolDeletionItems(u, pool) {
  const kept = (live, gone) => live.filter((t) => !gone.includes(t));
  const tokens = kept(u.tokens, u.deletedTokens);
  const places = new Map();
  for (const r of u.resources) {
    const key = `${r.project}/${r.environment}`;
    places.set(key, [...(places.get(key) ?? []), r.name]);
  }
  const targets = [...places].map(([env, rs]) => `${env}: ${names(rs)}`).join('; ');
  const gone = (xs, one, many) =>
    xs.length > 0 && `${xs.length === 1 ? one : many} ${names(xs)} ${xs.length === 1 ? 'is' : 'are'} deleted, since this is ${xs.length === 1 ? 'its' : 'their'} only pool (one that still owns an agent in another pool is revoked instead)`;
  return [
    u.agents > 0 && `${count(u.agents, 'agent')}: deleted, and their credentials stop working`,
    u.resources.length > 0 && `Deployment ${u.resources.length === 1 ? 'target' : 'targets'} ${targets}: removed from ${u.resources.length === 1 ? 'its environment' : 'their environments'}`,
    tokens.length > 0 && `Registration ${tokens.length === 1 ? 'token' : 'tokens'} ${names(tokens)} ${tokens.length === 1 ? 'loses' : 'lose'} the pool`,
    gone(u.deletedTokens, 'Registration token', 'Registration tokens'),
    `Pipelines that name the pool fail their jobs with "pool '${pool}' does not exist"`,
  ].filter(Boolean);
}

// poolInUse tells whether a pool needs the force delete: agents, live registration tokens naming
// it, or queued or running jobs.
export const poolInUse = (u) => u.agents > 0 || u.tokens.length > 0 || u.activeDispatches > 0;

// poolDeletionBlocker says what keeps a pool's delete from running, or '' when nothing does: queued
// or running jobs, or a permission at All scope the delete needs (scope(perm) is the caller's scope).
export function poolDeletionBlocker(u, scope) {
  const needs = [
    u.agents > 0 && 'agents.delete',
    u.deletedTokens.length > 0 && 'regtokens.revoke',
  ].filter((p) => p && scope(p) !== 'all');
  return [
    u.activeDispatches > 0 &&
      `${u.activeDispatches === 1 ? '1 job is' : `${u.activeDispatches} jobs are`} queued or running in this pool. Cancel ${u.activeDispatches === 1 ? 'its run or wait until it finishes' : 'their runs or wait until they finish'}, then delete the pool.`,
    needs.length > 0 && `Deleting this pool needs ${names(needs)} at All scope, which you do not hold.`,
  ]
    .filter(Boolean)
    .join(' ');
}

// projectDeletionItems are the sentences of what deleting a project destroys, from its delete
// preview, each left out when its count is zero; size reads a byte count.
export function projectDeletionItems(u, size) {
  const stored = [u.artifactBytes > 0 && `artifacts ${size(u.artifactBytes)}`, u.cacheBytes > 0 && `caches ${size(u.cacheBytes)}`].filter(Boolean);
  const targets = u.resources.map((r) => `${r.environment}/${r.name}${r.pool ? ' (pool)' : ''}`);
  const vms = u.resources.filter((r) => !r.pool).length;
  const pools = u.resources.length - vms;
  const kept = [vms > 0 && `the ${count(vms, 'agent')}`, pools > 0 && `the agents of ${count(pools, 'pool')}`].filter(Boolean).join(' and ');
  return [
    u.pipelines > 0 &&
      `${count(u.pipelines, 'pipeline')} with ${count(u.runs, 'run')}, their logs, test results and deployment history${stored.length > 0 ? ` (${names(stored)})` : ''}`,
    u.environments > 0 && `${count(u.environments, 'environment')} with their approval checks and locks`,
    targets.length > 0 && `Deployment ${targets.length === 1 ? 'target' : 'targets'} ${names(targets)}: ${kept} ${vms === 1 && pools === 0 ? 'keeps' : 'keep'} running, without ${targets.length === 1 ? 'that target' : 'those targets'}`,
    u.connections > 0 && `${count(u.connections, 'connection')} with their repositories and sealed credentials`,
    u.variableGroups > 0 && `${count(u.variableGroups, 'variable group')} with their secrets`,
    u.secureFiles > 0 && `${count(u.secureFiles, 'secure file')}`,
    u.folders > 0 && `${count(u.folders, 'pipeline folder')}`,
    u.channels > 0 && `${count(u.channels, 'notification channel')} of this project, with their subscriptions`,
    u.roleUsers > 0 &&
      `${count(u.roleUsers, 'user')} ${u.roleUsers === 1 ? 'loses' : 'lose'} their role here` +
        (u.onlyHereUsers.length > 0 ? `; ${names(u.onlyHereUsers)} ${u.onlyHereUsers.length === 1 ? 'holds' : 'hold'} no other role and ${u.onlyHereUsers.length === 1 ? 'loses' : 'lose'} all access` : ''),
    u.libraries > 0 && `${count(u.libraries, 'template library')} ${u.libraries === 1 ? 'stops' : 'stop'} applying to this project`,
    u.syncConnections.length > 0 &&
      `Template ${u.syncConnections.length === 1 ? 'library' : 'libraries'} ${names(u.syncConnections)} ${u.syncConnections.length === 1 ? 'loses' : 'lose'} the git sync that read a connection of this project`,
    u.ssoMappings > 0 && `${count(u.ssoMappings, 'SSO group mapping')} naming this project`,
    'The audit log keeps the history of all of it',
  ].filter(Boolean);
}

// projectDeletionBlocker says what keeps a project's delete from running, or '' when nothing does:
// an unfinished run, a run elsewhere still reading its artifacts, a run that has just finished, or
// a permission at All scope the delete needs. It is the server's rule (api/projects.go), so the
// dialog refuses before the call: scope(perm, project) is the caller's scope there, and a project
// role replaces the global one, so the project must be passed for the project-judged ones.
export function projectDeletionBlocker(u, scope, project) {
  const needs = [
    [u.pipelines, 'pipelines.delete', project],
    [u.runs, 'runs.delete', project],
    [u.connections, 'connections.delete', project],
    [u.environments, 'environments.edit', project],
    [u.resources.length, 'environments.resources.edit', project],
    [u.variableGroups, 'variablegroups.delete', project],
    [u.secureFiles, 'securefiles.delete', project],
    [u.folders, 'pipelines.folders.delete', project],
    [u.channels, 'notifications.edit', project],
    [u.roleUsers, 'users.edit', undefined],
    [u.libraries + u.syncConnections.length, 'templates.edit', undefined],
  ]
    .filter(([n, perm, where]) => n > 0 && scope(perm, where) !== 'all')
    .map(([, perm]) => perm);
  return [
    u.activeRuns > 0 &&
      `${u.activeRuns === 1 ? '1 run of this project has' : `${u.activeRuns} runs of this project have`} not finished. Cancel ${u.activeRuns === 1 ? 'it or wait until it finishes' : 'them or wait until they finish'}, then delete the project.`,
    u.downstreamActive > 0 &&
      `${count(u.downstreamActive, 'run')} of other projects still ${u.downstreamActive === 1 ? 'reads' : 'read'} its artifacts (unfinished, or a redeploy source). Wait until ${u.downstreamActive === 1 ? 'it finishes' : 'they finish'}, or delete their redeploy runs first.`,
    u.finishing > 0 && 'A run of this project has just finished. Try again in a moment.',
    needs.length > 0 && `Deleting this project needs ${names(needs)} at All scope, which you do not hold.`,
  ]
    .filter(Boolean)
    .join(' ');
}

// runDeletionItems are the sentences of what deleting one run loses, from its delete preview; size
// reads a byte count.
export function runDeletionItems(d, size) {
  const current = d.deployments.filter((e) => e.current).map((e) => e.environment);
  const envs = d.deployments.map((e) => e.environment);
  const downstream = d.downstreamRuns.map((r) => `${r.pipeline} #${r.number}`);
  return [
    d.artifacts > 0 ? `Its logs, test results and ${count(d.artifacts, 'artifact')} (${size(d.artifactBytes)})` : 'Its logs and test results',
    envs.length > 0 &&
      `${envs.length === 1 ? 'Environment' : 'Environments'} ${names(envs)} ${envs.length === 1 ? 'loses' : 'lose'} this deployment from ${envs.length === 1 ? 'its' : 'their'} history` +
        (current.length > 0 ? `; ${names(current)}, where it is the current deployment, ${current.length === 1 ? 'shows' : 'show'} the previous one` : ''),
    downstream.length > 0 && `Downstream ${downstream.length === 1 ? 'run' : 'runs'} ${names(downstream)} can no longer redeploy with its artifacts`,
  ].filter(Boolean);
}

// runDeletionBlocker says what keeps a run from being deleted and what to do, or '' when nothing does.
export function runDeletionBlocker(d) {
  return [
    d.active && 'The run has not finished. Cancel it or wait until it finishes, then delete it.',
    d.retained && 'The run is retained by a pin. Release the pin first; View retention leases shows who holds it.',
    d.downstreamActive && 'Runs of other pipelines still read its artifacts (unfinished, or a redeploy source). Wait until they finish, or delete their redeploy runs first.',
    d.finishing && 'The run has just finished. Try again in a moment.',
    d.redeployRuns.length > 0 &&
      `${d.redeployRuns.length === 1 ? 'Redeploy run' : 'Redeploy runs'} ${names(d.redeployRuns.map((n) => `#${n}`))} ${d.redeployRuns.length === 1 ? 'was' : 'were'} made from this run. Delete ${d.redeployRuns.length === 1 ? 'it' : 'them'} first.`,
  ]
    .filter(Boolean)
    .join(' ');
}
