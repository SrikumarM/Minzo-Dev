// SPDX-License-Identifier: Apache-2.0
//
// The environment checks editor (docs/web-ui.md section 8): kinds, a new check's config, reordering,
// the POST body, which check a 422 names, and the "Check execution order" row of each check (plan
// R91, R92). Config fields: docs/environments-and-approvals.md.
import { span } from './time.js';

export const KINDS = {
  branch_control: 'Branch control',
  required_template: 'Required template',
  approval: 'Approval',
  exclusive_lock: 'Exclusive lock',
};

// A new check's config; approval carries the defaults the server would fill.
const START = {
  branch_control: () => ({ allowedBranches: [''] }),
  required_template: () => ({ repository: '', paths: [''], refs: [''] }),
  approval: () => ({ approverRoles: [], approverUsers: [], minApprovals: 1, allowRequester: false, timeoutMinutes: 1440, instructions: '' }),
  exclusive_lock: () => ({}),
};

export const newCheck = (kind) => ({ kind, config: START[kind]() });

// FILE_KINDS are the kinds a secure file can have (ADR 0076).
export const FILE_KINDS = ['branch_control', 'approval'];

// freeKinds are the kinds of kinds list has no check of yet: one check per kind (plan R92).
export const freeKinds = (list, kinds = Object.keys(KINDS)) => kinds.filter((k) => !list.some((c) => c.kind === k));

// initials of a username or role name: the first letter of each of its first two words.
const initials = (name) =>
  name
    .split(/[\s._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0].toUpperCase())
    .join('');

const branch = (ref) => ref.replace(/^refs\/heads\//, '');

// fullRef is the ref the server stores for an entry of a ref list: one without refs/ becomes
// refs/heads/<entry>, as DecodeBranchControl does (internal/server/checks/checks.go). Letter case
// is kept, since refs/heads/Main and refs/heads/main are two branches.
export const fullRef = (ref) => (ref.trim().startsWith('refs/') ? ref.trim() : 'refs/heads/' + ref.trim());

// mergeBranches adds branch names picked from a repository to the typed lines of allowedBranches,
// each as the full ref the server would store, and returns the new lines. Every line the user
// typed is left exactly as typed, so a glob such as refs/heads/release/* survives; a blank line is
// filled before a line is appended, so the first pick replaces the empty line a new check starts
// with. A name already in the list, typed short or in full, is not added again - but a glob that
// would cover it is not read as having it, since only the server's matcher knows what it covers.
export function mergeBranches(lines, picked) {
  const out = [...(lines ?? [])];
  const have = new Set(out.filter((l) => l.trim()).map(fullRef));
  for (const name of picked) {
    const ref = fullRef(name);
    if (!name.trim() || have.has(ref)) continue;
    have.add(ref);
    const blank = out.findIndex((l) => !l.trim());
    if (blank < 0) out.push(ref);
    else out[blank] = ref;
  }
  return out;
}

// checkRow is a check's row of the "Check execution order" table (plan R91): display name, type,
// timeout or a dash, and details; an approval lists its approvers (users, then roles by name from
// roleName) with the first four as initials and the rest counted in more.
export function checkRow({ kind, config: c }, roleName = (id) => id) {
  const approval = kind === 'approval';
  const approvers = approval ? [...(c.approverUsers ?? []), ...(c.approverRoles ?? []).map((id) => roleName(id) ?? id)] : [];
  const details = {
    branch_control: () => (c.allowedBranches ?? []).map(branch).join(', '),
    required_template: () => `${c.repository}: ${(c.paths ?? []).join(', ')}`,
  }[kind];
  return {
    name: KINDS[kind] ?? kind,
    type: approval ? 'Approval' : 'Check',
    timeout: approval ? span((c.timeoutMinutes ?? 0) * 60) : '-',
    approvers,
    initials: approvers.slice(0, 4).map(initials),
    more: Math.max(0, approvers.length - 4),
    details: details ? details() : '',
  };
}

// move returns list with item i moved delta places, or list itself when that leaves the list.
export function move(list, i, delta) {
  const j = i + delta;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

const LISTS = ['allowedBranches', 'paths', 'refs', 'approverRoles', 'approverUsers'];
const NUMBERS = ['minApprovals', 'timeoutMinutes'];

// toBody is the POST body: the checks in order, list fields trimmed without blank lines (the editor
// keeps them while typing), numbers sent as numbers. Fields the editor does not show pass through.
export function toBody(list) {
  return list.map(({ kind, config }) => {
    const c = { ...config };
    for (const k of LISTS) if (Array.isArray(c[k])) c[k] = c[k].map((s) => s.trim()).filter(Boolean);
    for (const k of NUMBERS) if (k in c) c[k] = Number(c[k]);
    return { kind, config: c };
  });
}

// checkErrors splits a 422 message ("check 2 (approval): ..." per line, from 0) into the text per
// check position and the rest.
export function checkErrors(message) {
  const byIndex = {};
  const rest = [];
  for (const line of message.split('\n').map((l) => l.trim())) {
    const m = /^check (\d+) \([^)]*\): (.*)$/i.exec(line);
    if (m) byIndex[m[1]] = byIndex[m[1]] ? `${byIndex[m[1]]} ${m[2]}` : m[2];
    else if (line) rest.push(line);
  }
  return { byIndex, rest: rest.join(' ') };
}
