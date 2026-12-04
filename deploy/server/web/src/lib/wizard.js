// SPDX-License-Identifier: Apache-2.0
//
// The New pipeline wizard's pure rules (docs/web-ui.md, ADR 0026): which step the address allows,
// the address as state, names and paths drawn from a repository path, the Save and run rule, the
// status line, and the numbered lines of the YAML view. No DOM, so node --test loads it.

export const STEPS = [
  { id: 'connect', label: 'Connect', title: 'Where is your code?' },
  { id: 'select', label: 'Select', title: 'Select a repository' },
  { id: 'configure', label: 'Configure', title: 'Configure your pipeline' },
  { id: 'review', label: 'Review', title: 'Review your pipeline YAML' },
];

// The chosen values in the order they depend on each other: a change to one clears those after it
// in CLEARS (a new connection means another repository), but a new branch keeps the template.
// folder is carried along (so "New pipeline" from a folder's menu lands with that folder preset in
// the Review step) but it gates no step and nothing clears it, so it stays out of CLEARS and reached.
const KEYS = ['connection', 'repo', 'branch', 'template', 'path', 'folder'];
const CLEARS = { connection: ['repo', 'branch', 'template', 'path'], repo: ['branch', 'template', 'path'], template: ['path'] };

// parse reads the address's query into the wizard's state; a missing value is ''.
export function parse(query) {
  const step = query.get('step');
  return { step: STEPS.some((s) => s.id === step) ? step : 'connect', ...Object.fromEntries(KEYS.map((k) => [k, query.get(k) ?? ''])) };
}

// build is the query string of a state ('' for the first step with nothing chosen).
export function build(state) {
  const q = new URLSearchParams();
  if (state.step && state.step !== 'connect') q.set('step', state.step);
  for (const k of KEYS) if (state[k]) q.set(k, state[k]);
  const s = q.toString();
  return s && '?' + s;
}

// choose applies patch to state and clears what depended on a value that changed.
export function choose(state, patch) {
  const next = { ...state, ...patch };
  for (const [k, cleared] of Object.entries(CLEARS)) {
    if (k in patch && patch[k] !== state[k]) for (const c of cleared) if (!(c in patch)) next[c] = '';
  }
  return next;
}

// reached is the furthest step a state may show: each step needs what the one before chose.
export function reached(state) {
  const needs = [[], ['connection'], ['connection', 'repo', 'branch'], ['connection', 'repo', 'branch', 'template', ...(state.template === 'existing' ? ['path'] : [])]];
  let at = 0;
  while (at < 3 && needs[at + 1].every((k) => state[k])) at++;
  return at;
}

// guard returns the step to show: the one asked for, or the furthest allowed when it asks for more.
export const guard = (state) => STEPS[Math.min(STEPS.findIndex((s) => s.id === state.step), reached(state))].id;

export const stepIndex = (id) => STEPS.findIndex((s) => s.id === id);

// repoName is the last segment of a repository path: "team/web.git" is "web".
export const repoName = (path) => path.replace(/\/+$/, '').split('/').pop().replace(/\.git$/, '');

// defaultName is the pipeline name a repository path suggests, cut to the server's 100 characters.
export const defaultName = (path) => [...repoName(path)].slice(0, 100).join('');

// nameError is why a pipeline name cannot be saved, or '' (1 to 100 characters, as the server says).
export function nameError(name) {
  const n = [...name.trim()].length;
  return n === 0 ? 'Enter a name.' : n > 100 ? 'Use at most 100 characters.' : '';
}

// suggest filters the check's candidate paths by what is typed, keeping the server's order.
export const suggest = (candidates, typed) => (candidates ?? []).filter((c) => c.toLowerCase().includes(typed.trim().toLowerCase()));

// groupRepos folds a repository list into a tree: the namespace (everything before the last /) is
// the folder, the name after it the leaf. Repositories with no namespace come first, then the
// folders, each sorted without regard to case.
export function groupRepos(items) {
  const by = new Map();
  for (const r of items) {
    const cut = r.path.lastIndexOf('/');
    const group = cut < 0 ? '' : r.path.slice(0, cut);
    if (!by.has(group)) by.set(group, []);
    by.get(group).push({ ...r, name: r.path.slice(cut + 1) });
  }
  const byName = (a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' });
  return [...by.keys()]
    .sort(byName)
    .map((group) => ({ group, items: by.get(group).sort((a, b) => byName(a.name, b.name)) }));
}

// DEFAULT_PATH is the YAML path of a starter, which the user commits.
export const DEFAULT_PATH = 'pipeline.yml';
export const yamlPathFor = (template, checked) => (template === 'existing' ? checked : DEFAULT_PATH);

// checkKey names what a file check was about, so an edited branch or path makes it stale.
export const checkKey = (connection, repo, branch, path) => [connection, repo, branch, path].join('\n');

// fresh is the check when it was made for key, else null.
export const fresh = (check, key) => (check && check.key === key ? check : null);

// found: the check read the file (the server leaves content out when it is missing).
export const found = (check) => typeof check?.content === 'string';

// saveAndRunAllowed: only when the last check, made for the current branch and path, says the file
// compiles at the branch head, and the user may queue runs.
export const saveAndRunAllowed = (check, key, mayQueue) => mayQueue && fresh(check, key)?.ok === true;

// statusLine is the review step's one line about the file: {tone: 'idle'|'ok'|'bad', text}.
export function statusLine({ template, repo, branch, path, check }) {
  const where = `${repo}@${branch}`;
  if (template === 'existing') {
    if (!check) return { tone: 'idle', text: `Check again to read ${path} from ${where}.` };
    if (!found(check)) return { tone: 'bad', text: `${path} is not in ${where}.` };
    return check.ok ? { tone: 'ok', text: `Found at ${path}, compiles.` } : { tone: 'bad', text: `Found at ${path}, but it does not compile.` };
  }
  if (!check) return { tone: 'idle', text: `Commit this file to ${where} as ${path}, then Save. The server never writes to your repository.` };
  if (!found(check)) return { tone: 'bad', text: `${path} is not in ${where} yet. Commit it, then check again.` };
  return check.ok ? { tone: 'ok', text: 'The file exists and compiles.' } : { tone: 'bad', text: 'The file exists but does not compile.' };
}

// numbered splits text into lines with their numbers; a final newline does not start another line.
export function numbered(text) {
  const lines = text.split('\n');
  if (lines.length > 1 && lines.at(-1) === '') lines.pop();
  return lines.map((t, i) => ({ n: i + 1, text: t.replace(/\r$/, '') }));
}

// downloadName is the file name for Download: the last segment of the YAML path.
export const downloadName = (path) => path.split('/').pop() || DEFAULT_PATH;

// describe is the one-line description of a connection: the kind's label and the URL's host.
export function describe(conn, kinds) {
  const label = kinds.find((k) => k.kind === conn.kind)?.label ?? conn.kind;
  let host = '';
  try {
    host = new URL(conn.url).host;
  } catch {
    // a URL that does not parse shows the label alone
  }
  return host ? `${label} at ${host}` : label;
}

// failure is the sentence for a failed call: a host limit says when to retry.
export const failure = (err) => (err?.status === 429 ? 'The git host is limiting calls. Try again in a minute.' : (err?.message ?? 'The call failed. Retry in a moment.'));

// listMode is how the Select step shows a repository list state: 'list' (also while loading), or
// 'typed' when the kind has no list or the call failed for a reason a retry will not mend. A host
// limit (429) stays in 'list': the user retries after the wait the message names.
export function listMode({ loading, listable, error }) {
  if (loading) return 'list';
  if (error) return error.status === 429 ? 'list' : 'typed';
  return listable ? 'list' : 'typed';
}

// filterRepos keeps the repositories whose path or description holds q in any letter case.
export function filterRepos(items, q) {
  const s = q.toLowerCase();
  return s ? items.filter((r) => r.path.toLowerCase().includes(s) || (r.description ?? '').toLowerCase().includes(s)) : items;
}

// The edited YAML lives in sessionStorage only; a blocked store means the edit lasts until the page closes.
export const editKey = (project, template, path) => `ci.wizard.${project}.${template}.${path}`;

export function loadEdit(key) {
  try {
    return sessionStorage.getItem(key);
  } catch {
    return null;
  }
}

export function saveEdit(key, text) {
  try {
    if (text == null) sessionStorage.removeItem(key);
    else sessionStorage.setItem(key, text);
  } catch {
    // blocked or full: the edit is kept in the page only
  }
}
