// SPDX-License-Identifier: Apache-2.0
//
// Template library helpers (docs/templates.md): the pending changes of a working copy, the path
// rule the server applies, and a line diff for the history view. Pure: node --test loads it.

// PATH is the server's rule for a library file (internal/server/api/templates.go).
const PATH = /^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)*\.(yml|yaml)$/;

// pathProblem says why p cannot name a library file, or returns '' when it can.
export function pathProblem(p, files = {}) {
  if (!PATH.test(p) || p.split('/').some((s) => s === '.' || s === '..') || p.length > 256) {
    return 'Use folders and a name of letters, digits, ".", "_" and "-", ending in .yml or .yaml, such as steps/build.yml.';
  }
  return p in files ? `${p} exists.` : clash(p, files);
}

// clash says why p cannot be a file or folder among files because git keeps a path as one or the
// other: a folder above p is a file, or p is the folder of a file. '' when it can.
export function clash(p, files) {
  const segs = p.split('/');
  for (let i = 1; i < segs.length; i++) {
    const up = segs.slice(0, i).join('/');
    if (up in files) return `${up} is a file, so it cannot hold ${p}.`;
  }
  return Object.keys(files).some((f) => f.startsWith(p + '/')) ? `${p} is a folder.` : '';
}

// changes returns the body of a save: {path: text} for each new or changed file of work and
// {path: null} for each file of head that work no longer has.
export function changes(head, work) {
  const out = {};
  for (const [p, text] of Object.entries(work)) if (head[p] !== text) out[p] = text;
  for (const p of Object.keys(head)) if (!(p in work)) out[p] = null;
  return out;
}

// withChanges is the other way round: the files of head with changes applied, as a saved version
// would hold them.
export function withChanges(head, changes) {
  const out = { ...head };
  for (const [p, text] of Object.entries(changes)) {
    if (text === null) delete out[p];
    else out[p] = text;
  }
  return out;
}

// lineDiff returns the lines of a and b as [{op, text}], op ' ' for a kept line, '-' for a line of
// a only and '+' for a line of b only, by longest common subsequence. Past MAX cells the whole of a
// is removed and the whole of b added, which is still a correct diff.
const MAX = 4_000_000;
export function lineDiff(a, b) {
  const x = a === '' ? [] : a.replace(/\n$/, '').split('\n');
  const y = b === '' ? [] : b.replace(/\n$/, '').split('\n');
  if (x.length * y.length > MAX) return [...x.map((t) => ({ op: '-', text: t })), ...y.map((t) => ({ op: '+', text: t }))];
  const n = x.length;
  const m = y.length;
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) lcs[i][j] = x[i] === y[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
  const out = [];
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && x[i] === y[j]) {
      out.push({ op: ' ', text: x[i] });
      i++;
      j++;
    } else if (i < n && (j === m || lcs[i + 1][j] >= lcs[i][j + 1])) {
      out.push({ op: '-', text: x[i++] });
    } else {
      out.push({ op: '+', text: y[j++] });
    }
  }
  return out;
}

// fileDiffs compares two versions' files: [{path, status, lines}] by path, status added, deleted
// or changed; unchanged files are left out.
export function fileDiffs(before, after) {
  const paths = [...new Set([...Object.keys(before), ...Object.keys(after)])].sort();
  const out = [];
  for (const p of paths) {
    if (before[p] === after[p]) continue;
    const status = !(p in before) ? 'added' : !(p in after) ? 'deleted' : 'changed';
    out.push({ path: p, status, lines: lineDiff(before[p] ?? '', after[p] ?? '') });
  }
  return out;
}

// applyChoices is what the caller may pick for where a library applies, as the server's mayApply
// judges it (ADR 0031): adding a project needs pipelines.edit there, so the options are the projects
// it applies to already and those; every project needs perm (templates.create or .edit) and
// pipelines.edit at All on the global role. A library that applies to every project already may be
// narrowed to any. scope is session.scope; was is {allProjects, projects} before the change.
export function applyChoices(projects, was, scope, perm) {
  const has = (p) => was.projects.some((w) => w.toLowerCase() === p.toLowerCase());
  return {
    projects: was.allProjects ? projects : projects.filter((p) => has(p) || scope('pipelines.edit', p)),
    all: was.allProjects || (scope(perm) === 'all' && scope('pipelines.edit') === 'all'),
  };
}
