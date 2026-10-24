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
export const RUN_FILTERS = ['q', 'state', 'repository', 'requestedFor', 'branch'];

// filterQuery is the "&q=..&state=.." tail of GET /api/runs for the filters set; blank ones are left out.
export function filterQuery(filters) {
  return RUN_FILTERS.map((k) => [k, String(filters[k] ?? '').trim()])
    .filter(([, v]) => v)
    .map(([k, v]) => `&${k}=${encodeURIComponent(v)}`)
    .join('');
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
