// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Pipelines screen and the pipeline page (plan R59-R70): the Recent order,
// the All tree of folders, the folder picker's paths, a run's title and the pass rate.

const byName = (a, b) => a.name.localeCompare(b.name);

// folderTree is the All tab's tree of a pipeline list: {folders: [{name, path, folders,
// pipelines}], pipelines} from the root, each level sorted by name. Built from the pipelines the
// caller sees, so a folder shows only when it holds one of them (R61, R75).
export function folderTree(pipelines) {
  const root = { name: '', path: '', folders: [], pipelines: [] };
  const index = new Map([['', root]]);
  const node = (path) => {
    if (!index.has(path)) {
      const at = path.lastIndexOf('/');
      const n = { name: path.slice(at + 1), path, folders: [], pipelines: [] };
      node(at < 0 ? '' : path.slice(0, at)).folders.push(n);
      index.set(path, n);
    }
    return index.get(path);
  };
  for (const p of pipelines) node(p.folder).pipelines.push(p);
  for (const n of index.values()) n.folders.sort(byName), n.pipelines.sort(byName);
  return root;
}

// recent is the Recent tab: the pipelines that have runs, newest run first (R60).
export const recent = (pipelines) =>
  pipelines.filter((p) => p.lastRun).sort((a, b) => Date.parse(b.lastRun.createdAt) - Date.parse(a.lastRun.createdAt) || byName(a, b));

// folderPaths lists every folder of the pipelines and each of its parents once, sorted, for the
// folder picker (R63).
export function folderPaths(pipelines) {
  const out = new Set();
  for (const { folder } of pipelines) {
    const segs = folder ? folder.split('/') : [];
    segs.forEach((_, i) => out.add(segs.slice(0, i + 1).join('/')));
  }
  return [...out].sort();
}

// runTitle is a run as lists name it: "build number • commit message", or the build number alone
// when the run stores no message (R66, AE17).
export const runTitle = (run) => (run.sourceMessage ? `${run.buildNumber} • ${run.sourceMessage}` : run.buildNumber);

// passRate is Succeeded and SucceededWithIssues over completed runs as a whole percent, or null
// with no completed run (R70).
export const passRate = (a) => (a.completed ? `${Math.round((100 * (a.succeeded + a.succeededWithIssues)) / a.completed)}%` : null);
