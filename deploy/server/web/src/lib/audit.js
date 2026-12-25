// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Audit log's explorer (docs/web-ui.md section 15, ADR 0046): the numbered-page
// list, an event as a sentence, where it came from, its details as fields or as a before/after diff,
// the quick date ranges and the CSV export. The server applies the field filters and the free-text
// search (store.CountAudit).

import { titleOf } from './requests.js';

// pageList is the page numbers a numbered pager shows: the first and last page, the current page and
// its neighbours, with '…' standing in for a run that is left out. One page returns []; small counts
// return every page.
export function pageList(page, pages) {
  if (pages <= 1) return [];
  const want = [...new Set([1, pages, page - 1, page, page + 1])].filter((n) => n >= 1 && n <= pages).sort((a, b) => a - b);
  const out = [];
  let prev = 0;
  for (const n of want) {
    if (n - prev > 1) out.push('…');
    out.push(n);
    prev = n;
  }
  return out;
}

const plain = (v) => v != null && typeof v === 'object' && !Array.isArray(v);

// shown is a value as a person reads it: yes or no, a list with commas, "(not set)" for no value, and
// compact JSON for what is left.
export function shown(v) {
  if (v == null || v === '') return '(not set)';
  if (typeof v === 'boolean') return v ? 'yes' : 'no';
  if (Array.isArray(v) && !v.some((x) => typeof x === 'object')) return v.length ? v.join(', ') : '(none)';
  return typeof v === 'string' ? v : JSON.stringify(v);
}

const WORD = { url: 'URL', id: 'ID', ids: 'IDs', sso: 'SSO', mfa: 'MFA', yaml: 'YAML', mcp: 'MCP', tls: 'TLS', sha: 'SHA', otp: 'OTP' };
// label is a field's dotted path in words: "defaultBranch" reads "Default branch".
export function label(path) {
  const words = path
    .replace(/\.config\./g, '.')
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .split(/[._ ]+/)
    .map((w) => WORD[w.toLowerCase()] ?? w.toLowerCase())
    .join(' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// flatten lists the leaves of a document by dotted path; an array or an empty object is one leaf.
export function flatten(value, prefix = '') {
  if (!plain(value) || Object.keys(value).length === 0) return [{ path: prefix, value }];
  return Object.entries(value).flatMap(([k, v]) => flatten(v, prefix ? `${prefix}.${k}` : k));
}

const PAIRS = [
  ['old', 'new'],
  ['before', 'after'],
];

// listed turns a list of objects, such as an environment's checks, into one object, so that two
// versions of it compare field by field: "approval 1", "approval 2". An id is new on every save.
const listed = (v) => Object.fromEntries((Array.isArray(v) ? v : []).map(({ id: _, ...x }, i) => [`${x.kind ?? 'item'} ${i + 1}`, x]));

// auditDetails reads an event's data as {diff, fields}. When data holds an old/new (or
// before/after) pair, diff lists each leaf that differs as {path, kind: changed | added | removed,
// before, after} (null otherwise) and fields lists the rest of the data; without a pair fields lists
// all of it. A pair of values that are not objects (two lists) is one row with the path "value".
export function auditDetails(data) {
  if (!plain(data)) return { diff: null, fields: [] };
  const pair = PAIRS.find(([a, b]) => a in data && b in data);
  if (!pair) return { diff: null, fields: flatten(data).filter((f) => f.path) };
  const [a, b] = pair;
  const objects = [data[a], data[b]].some((v) => Array.isArray(v) && v.some(plain));
  const side = (v) => new Map(flatten(objects ? listed(v) : v).filter((f) => f.path || !plain(f.value)).map((f) => [f.path || 'value', f.value]));
  const before = side(data[a]);
  const after = side(data[b]);
  const diff = [];
  for (const path of new Set([...before.keys(), ...after.keys()])) {
    const x = before.get(path);
    const y = after.get(path);
    if (JSON.stringify(x) === JSON.stringify(y)) continue;
    diff.push({ path, kind: !before.has(path) ? 'added' : !after.has(path) ? 'removed' : 'changed', before: x, after: y });
  }
  const { [a]: _a, [b]: _b, ...rest } = data;
  return { diff, fields: flatten(rest).filter((f) => f.path) };
}

// changes is an event's before/after rows for a person, [] when it changed nothing: {field, before,
// after}, the values as text. A variable's name and a permission's id stay as they are written.
export function changes(e) {
  const { diff, fields } = auditDetails(e.data);
  if (!diff) return [];
  const name = (path) => {
    if (e.action === 'variablegroup.update' || (e.action === 'role.update' && path.includes('.'))) return path;
    if (path === 'value') return e.action === 'pipeline.update' ? 'Folder' : 'Value';
    return label(path);
  };
  // a role's old name and description sit in "before", beside its permissions in old and new
  const was = e.action === 'role.update' ? fields.filter((f) => f.path.startsWith('before.')).map((f) => ({ path: f.path.slice(7), kind: 'changed', before: f.value, after: e.data[f.path.slice(7)] })) : [];
  return [...was.filter((d) => d.before !== d.after), ...diff].map((d) => ({ field: name(d.path), kind: d.kind, before: shown(d.before), after: d.kind === 'removed' ? '(removed)' : shown(d.after) }));
}

const SIGN_IN = { password: 'a password', oidc: 'single sign-on', token: 'an API token' };
// Shown on their own in an opened event, so facts leaves them out.
const ORIGIN = ['address', 'clientAddress', 'forwardedFor', 'userAgent', 'signedInWith', 'before', 'after', 'old', 'new'];

// facts lists the rest of an event's data as {name, value}, then how its user signed in.
export function facts(e) {
  const d = e.data ?? {};
  const rest = flatten(Object.fromEntries(Object.entries(d).filter(([k]) => !ORIGIN.includes(k)))).filter((f) => f.path);
  const how = SIGN_IN[d.signedInWith];
  return [...rest.map((f) => ({ name: label(f.path), value: shown(f.value) })), ...(how ? [{ name: 'Signed in with', value: how }] : [])];
}

export const addressOf = (e) => e.data?.address ?? e.data?.clientAddress ?? '';

const PRIVATE = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.|f[cd][0-9a-f]{2}:|fe80:)/i;
const LOCAL = /^(127\.|::1$)/;
const place = (a) => (LOCAL.test(a) ? 'The server itself' : PRIVATE.test(a) ? 'Private address' : 'Public address');

// route is the way a request took to the server, as {address, note, trusted}: what the sender said
// came first (a hint, anyone can write it), the address the server worked out, the proxies after it.
export function route(e) {
  const address = addressOf(e);
  if (!address) return [];
  const hops = (e.data.forwardedFor ?? '').split(',').map((s) => s.trim()).filter(Boolean);
  const at = hops.lastIndexOf(address);
  const all = at < 0 ? [...hops, address] : hops;
  const trusted = at < 0 ? hops.length : at;
  return all.map((a, i) => ({ address: a, trusted: i === trusted, note: i < trusted ? 'Reported by the sender' : i > trusted ? 'Proxy' : place(a) }));
}

const BROWSERS = [
  [/Edg\//, 'Edge'],
  [/OPR\//, 'Opera'],
  [/Firefox\//, 'Firefox'],
  [/Chrome\//, 'Chrome'],
  [/Safari\//, 'Safari'],
];
const SYSTEMS = [
  [/Android/, 'Android'],
  [/iPhone|iPad/, 'iOS'],
  [/Windows/, 'Windows'],
  [/Mac OS X/, 'macOS'],
  [/Linux/, 'Linux'],
];

// program names a User-Agent: "Chrome on Windows", or "curl 8.9.1" for a program.
export function program(ua) {
  if (!ua) return '';
  const find = (list) => list.find(([re]) => re.test(ua))?.[1];
  const browser = find(BROWSERS);
  const system = find(SYSTEMS);
  if (browser) return system ? `${browser} on ${system}` : browser;
  return ua.split(' ')[0].replace('/', ' ');
}

// NOUN and VERB make the sentence of a plain event, "agent.delete": "Deleted agent".
const NOUN = {
  agent: 'agent',
  'agent.version': 'agent version',
  apitoken: 'API token',
  'auth.oidc_provider': 'sign-in provider',
  'backup.destination': 'backup destination',
  'backup.job': 'backup job',
  connection: 'connection',
  environment: 'environment',
  'environment.resource': 'environment resource',
  folder: 'folder',
  'notification.channel': 'notification channel',
  'notification.subscription': 'notification subscription',
  'org.branding': 'branding',
  pipeline: 'pipeline',
  pool: 'pool',
  project: 'project',
  regtoken: 'registration token',
  robot: 'registration token',
  role: 'role',
  run: 'run',
  securefile: 'secure file',
  task: 'task',
  template: 'template library',
  user: 'user',
  variablegroup: 'variable group',
};
const VERB = {
  add: 'Added',
  authorize: 'Authorized',
  cancel: 'Canceled',
  create: 'Added',
  delete: 'Deleted',
  disable: 'Disabled',
  edit: 'Changed',
  enable: 'Enabled',
  import: 'Imported',
  queue: 'Queued',
  register: 'Registered',
  release: 'Released',
  remove: 'Removed',
  rename: 'Renamed',
  renew: 'Renewed',
  rerun: 'Reran',
  resume: 'Resumed',
  retain: 'Kept',
  revoke: 'Revoked',
  rotate: 'Rotated',
  run: 'Started',
  test: 'Tested',
  update: 'Changed',
  upload: 'Uploaded',
};
// SAY holds the events that read differently. One that ends in "." names no target.
const SAY = {
  'access.denied': 'Was refused:',
  'agent.reregister': 'Registered again agent',
  'agent.sealkey.set': 'Set the secret encryption key of agent',
  'agent.update.pool.request': 'Asked for an update of the agents in pool',
  'agent.update.request': 'Asked for an update of agent',
  'agent.version.default': 'Set the default agent version to',
  'agent.version.file.delete': 'Deleted a file of agent version',
  'approval.approve': 'Approved the release to',
  'approval.expire': 'Let an approval expire for',
  'approval.reject': 'Rejected the release to',
  'audit.export_view': 'Opened an audit log backup.',
  'auth.bootstrap_admin': 'Set up administrator',
  'auth.login': 'Signed in.',
  'auth.login_failed': 'Failed to sign in.',
  'auth.logout': 'Signed out.',
  'auth.mfa_failed': 'Failed the two-step check.',
  'auth.password_change': 'Changed their password.',
  'auth.rate_limited': 'Blocked after too many failed sign-ins.',
  'auth.settings_update': 'Changed the sign-in rules.',
  'auth.setup_admin': 'Set up administrator',
  'backup.restore': 'Restored a backup.',
  'backup.restore_failed': 'Failed to restore a backup.',
  'backup.restore_start': 'Started to restore a backup.',
  'environment.checks.update': 'Changed the approval rules of',
  'environment.reorder': 'Changed the order of the environments in',
  'environment.rollback': 'Rolled back',
  'mcp.tool': 'Used the MCP tool',
  'org.active_branding_update': 'Changed the active branding.',
  'org.branding_logo_delete': 'Removed the logo of branding',
  'org.branding_logo_update': 'Changed the logo of branding',
  'org.default_branding_update': 'Changed the default branding.',
  'org.logo_delete': 'Removed the logo.',
  'org.logo_update': 'Changed the logo.',
  'org.mcp_update': 'Changed the MCP setting.',
  'org.settings_update': 'Changed the organization settings.',
  'org.smtp_test': 'Tested the email settings.',
  'org.smtp_update': 'Changed the email settings.',
  'pipeline.yaml.commit': 'Committed the YAML of pipeline',
  'request.approve': 'Approved:',
  'request.cancel': 'Withdrew the request:',
  'request.create': 'Asked for approval:',
  'request.reject': 'Rejected:',
  'request.secret': 'Read the one-time secret of:',
  'request.settings_update': 'Changed the approval settings.',
  'retention.pass': 'Deleted what retention no longer keeps.',
  'retention.update': 'Changed the retention of',
  'run.redeploy': 'Redeployed run',
  'run.stage.start': 'Started a stage of run',
  'securefile.checks': 'Changed the approval rules of secure file',
  'securefile.pipelines': 'Changed the pipeline permissions of secure file',
  'securefile.properties': 'Changed the properties of secure file',
  'securefile.replace': 'Replaced the content of secure file',
  'template.pull': 'Pulled template library',
  'template.push': 'Pushed template library',
  'template.tag.delete': 'Deleted a tag of template library',
  'template.tag.set': 'Set a tag of template library',
  'template.version.create': 'Added a version of template library',
  'user.identity_link': 'Linked a single sign-on account to',
  'user.mfa_disable': 'Turned off their two-step sign-in.',
  'user.mfa_enrol': 'Turned on their two-step sign-in.',
  'user.mfa_reset': 'Reset the two-step sign-in of',
  'user.mfa_resync': 'Resynced the two-step sign-in of',
  'user.mfa_self_reset': 'Reset their two-step sign-in.',
  'user.password_reset': 'Reset the password of',
  'user.preferences_update': 'Changed their preferences.',
};

// sentence says what happened as {text, target}; target is "" when the event names none. userName
// gives a user id's name, or "" when the viewer may not read the users. An event this build does not
// know reads as its code.
export function sentence(e, userName = () => '') {
  const d = e.data ?? {};
  const user = () => d.username || userName(e.targetId) || `user ${e.targetId}`;
  if (e.action === 'role.assign' || e.action === 'role.revoke') {
    const text = e.action === 'role.assign' ? `Gave ${user()} the role` : `Took from ${user()} the role`;
    return { text, target: `${d.role ?? ''}${d.project ? ` in ${d.project}` : ''}` };
  }
  const cut = e.action.replace(/_(create|update|delete)$/, '.$1').match(/^(.+)\.([a-z]+)$/) ?? [];
  const text = SAY[e.action] ?? (NOUN[cut[1]] && VERB[cut[2]] ? `${VERB[cut[2]]} ${NOUN[cut[1]]}` : '');
  if (!text) return { text: e.action, target: [e.targetType, e.targetId].join(' ').trim() };
  if (text.endsWith('.')) return { text: text.slice(0, -1) + (d.reason ? `: ${String(d.reason).replaceAll('_', ' ')}` : ''), target: '' };
  if (e.targetType === 'user') return { text, target: user() };
  if (e.targetType === 'approvalrequest') return { text, target: titleOf({ kind: d.kind ?? 'request', name: d.name }) };
  if (e.targetType === 'run') return { text, target: d.pipeline && d.number ? `${d.pipeline} #${d.number}` : e.targetId };
  if (e.action.startsWith('approval.')) return { text, target: d.environment || (d.secureFile && `secure file ${d.secureFile}`) || d.job || d.stage || e.targetId };
  return { text, target: String(d.name || (e.action === 'environment.checks.update' && d.environment) || d.path || d.project || e.targetId) };
}

const NO_ONE = { 'auth.login_failed': 'Not signed in', 'auth.rate_limited': 'Not signed in', 'agent.register': 'Build agent', 'agent.reregister': 'Build agent', 'agent.sealkey.set': 'Build agent' };
// actorLabel is the name an event's Who column shows; one nobody signed in did is the server's own,
// an agent's, or that of someone who never got in.
export const actorLabel = (e) => e.actorName || (e.actor ?? NO_ONE[e.action] ?? 'Minzo server');

// localInput is t (ms) as a datetime-local field reads it, in the browser's zone.
export function localInput(t) {
  const d = new Date(t);
  const two = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`;
}

// RANGES are the quick date ranges: a label and how far back "From" is set; "To" is left open.
export const RANGES = [
  { label: 'Last hour', ms: 3600000 },
  { label: 'Last 24 hours', ms: 86400000 },
  { label: 'Last 7 days', ms: 7 * 86400000 },
  { label: 'Last 30 days', ms: 30 * 86400000 },
];

// who is an event's actor in one line: the display name with the username, or the username alone.
export const who = (e) => (e.actor == null ? 'system' : e.actorName && e.actorName !== e.actor ? `${e.actorName} (${e.actor})` : e.actor);

// actorName comes last, so a tool that reads the older columns by position still works.
const COLUMNS = ['id', 'time', 'actor', 'action', 'targetType', 'targetId', 'data', 'actorName'];

// A cell that starts with = + - @ or a control character would run as a formula in a spreadsheet,
// so it gets a leading quote; a cell with a comma, quote or line break is quoted.
function cell(v) {
  let s = String(v ?? '');
  if (/^[=+\-@\t\r]/.test(s)) s = `'${s}`;
  return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
}

// auditCsv writes events as CSV with a header line, CRLF line ends and the data as JSON; an event
// with no actor reads "system" as it does on the screen.
export function auditCsv(events) {
  const lines = events.map((e) => [e.id, e.at, e.actor ?? 'system', e.action, e.targetType, e.targetId, e.data ? JSON.stringify(e.data) : '', e.actorName ?? ''].map(cell).join(','));
  return [COLUMNS.join(','), ...lines].join('\r\n') + '\r\n';
}

// matches keeps an event whose actor, action, target type, target id or address holds every word of
// q, without regard to case, as the live log's search does. The Audit log's Load view filters a
// backup's rows with it in the browser.
export function matches(e, q) {
  const hay = [e.actor ?? 'system', e.action, e.targetType, e.targetId, addressOf(e)].join(' ').toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}
