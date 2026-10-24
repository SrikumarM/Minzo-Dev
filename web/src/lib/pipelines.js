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
