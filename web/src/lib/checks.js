// SPDX-License-Identifier: Apache-2.0
//
// The environment checks editor (docs/web-ui.md section 8): kinds, a new check's config, reordering,
// the POST body, and which check a 422 names. Config fields: docs/environments-and-approvals.md.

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
