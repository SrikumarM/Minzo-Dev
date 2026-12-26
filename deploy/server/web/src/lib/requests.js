// SPDX-License-Identifier: Apache-2.0
//
// Words of the approval requests (ADR 0071): what a request would do, what goes with it, how it
// ended, and the kinds of change that can need approval. Pure: node --test loads it.
import { changes, facts as fields } from './audit.js';
import { bytes } from './run.js';

// GROUPS are the kinds as the settings list them. A kind this build does not know is listed last.
const GROUPS = [
  {
    label: 'People and access',
    kinds: {
      'user.create': 'Add a user',
      'user.roles': "Change a user's roles",
      'user.delete': 'Delete a user',
      'user.signin': "Change a user's email or sign-in options",
      'user.password': "Reset a user's password",
      'user.mfa': "Reset a user's two-step sign-in",
      'user.disable': 'Disable a user',
      'user.enable': 'Enable a user',
      'role.save': 'Add or change a role',
      'role.delete': 'Delete a role',
      'signin.provider': 'Add, change or delete a sign-in provider',
      'signin.settings': 'Change the sign-in rules',
      'approval.settings': 'Change these approval settings',
    },
  },
  {
    label: 'Deletes',
    kinds: {
      'project.delete': 'Delete a project',
      'pipeline.delete': 'Delete a pipeline',
      'folder.delete': 'Delete a pipeline folder',
      'run.delete': 'Delete a run',
      'environment.delete': 'Delete an environment',
      'pool.delete': 'Delete a pool',
      'agent.delete': 'Delete an agent',
      'agentversion.delete': 'Delete an agent version',
      'task.delete': 'Delete an imported task or one of its versions',
      'regtoken.delete': 'Revoke or delete a registration token',
      'connection.delete': 'Delete a connection',
      'variablegroup.delete': 'Delete a variable group',
      'securefile.delete': 'Delete a secure file',
      'templatelibrary.delete': 'Delete a template library',
      'notification.delete': 'Delete a notification channel or subscription',
      'backup.delete': 'Delete a backup destination or job',
    },
  },
  {
    label: 'Other changes',
    kinds: {
      'project.create': 'Add a project',
      'pipeline.save': 'Add a pipeline or change its settings',
      'pipeline.disable': 'Disable or resume a pipeline',
      'environment.save': 'Add or change an environment',
      'environment.checks': "Change an environment's checks",
      'environment.targets': "Change an environment's deployment targets",
      'connection.save': 'Add or change a connection',
      'variablegroup.save': 'Add or change a variable group',
      'securefile.update': 'Rename a secure file or change its properties',
      'securefile.replace': 'Replace the content of a secure file',
      'securefile.pipelines': "Change a secure file's pipeline permissions",
      'securefile.checks': "Change a secure file's checks",
      'template.save': "Add or change a template library, or its tags",
      'pool.create': 'Add a pool',
      'pool.update': 'Change the settings of a pool',
      'agent.save': 'Change, enable or disable an agent',
      'agentversion.default': 'Choose the default agent version',
      'regtoken.save': 'Add, change, renew or rotate a registration token',
      'notification.save': 'Add or change a notification channel or subscription',
      'backup.save': 'Add or change a backup destination or job',
      'retention.save': 'Change the retention rules',
      'org.settings': 'Change the organization, email or MCP settings',
    },
  },
];

// groupsOf is GROUPS with only the kinds this server has, the unknown ones at the end.
export function groupsOf(available) {
  const groups = GROUPS.map((g) => ({ label: g.label, kinds: Object.entries(g.kinds).filter(([k]) => available.includes(k)) }));
  const known = new Set(GROUPS.flatMap((g) => Object.keys(g.kinds)));
  groups.at(-1).kinds.push(...available.filter((k) => !known.has(k)).map((k) => [k, k]));
  return groups.filter((g) => g.kinds.length);
}

// PHRASE names the kinds that are not a verb and the object, such as "Add project web".
const PHRASE = {
  'user.roles': 'Change the roles of user',
  'user.signin': 'Change the sign-in of user',
  'user.password': 'Reset the password of user',
  'user.mfa': 'Reset the two-step sign-in of user',
  'signin.settings': 'Change the sign-in rules',
  'approval.settings': 'Change the approval settings',
  'environment.checks': 'Change the checks of environment',
  'environment.targets': 'Change the deployment target',
  'securefile.update': 'Rename or change the properties of secure file',
  'securefile.replace': 'Replace the content of secure file',
  'securefile.pipelines': 'Change the pipeline permissions of secure file',
  'securefile.checks': 'Change the checks of secure file',
  'agentversion.default': 'Choose the default agent version',
  'retention.save': 'Change the retention rules of',
  'org.settings': 'Change the organization settings',
};
const VERB = { create: 'Add', add: 'Add', delete: 'Delete', remove: 'Delete', disable: 'Disable', enable: 'Enable', resume: 'Resume', renew: 'Renew', revoke: 'Revoke', rotate: 'Rotate' };
const NOUN = {
  agentversion: 'agent version',
  backup: 'backup',
  notification: 'notification',
  regtoken: 'registration token',
  securefile: 'secure file',
  signin: 'sign-in provider',
  template: 'template library',
  templatelibrary: 'template library',
  variablegroup: 'variable group',
};

// titleOf says what a request does: "Add user bob", "Delete project web".
export function titleOf(r) {
  const noun = r.kind.split('.')[0];
  const verb = r.kind.endsWith('.delete') && noun !== 'regtoken' ? 'Delete' : (VERB[(r.events?.[0]?.action ?? r.kind).split(/[._]/).at(-1)] ?? 'Change');
  const text = PHRASE[r.kind] ?? `${verb} ${NOUN[noun] ?? noun}`;
  return r.name ? `${text} ${r.name}` : text.replace(/ of$/, '');
}

// COUNTS are the counts of a delete worth reading before a decision, in reading order.
const COUNTS = [
  ['pipelines', 'pipeline'],
  ['runs', 'run'],
  ['retainedRuns', 'pinned run'],
  ['artifacts', 'artifact'],
  ['environments', 'environment'],
  ['connections', 'connection'],
  ['variableGroups', 'variable group'],
  ['secureFiles', 'secure file'],
  ['agents', 'agent'],
  ['deletedTokens', 'registration token'],
  ['checks', 'check'],
  ['resources', 'deployment target'],
];

// goesWith says what goes with a deleted object, such as ["3 pipelines", "12 runs", "46.0 MB of
// artifacts"]: the counts the server took when the delete was asked for, the zeros left out.
export function goesWith(r) {
  if (!r.kind.endsWith('.delete')) return [];
  const d = r.events[0]?.data ?? {};
  const counts = COUNTS.filter(([k]) => d[k] > 0).map(([k, word]) => `${d[k]} ${word}${d[k] === 1 ? '' : 's'}`);
  return d.artifactBytes > 0 ? [...counts, `${bytes(d.artifactBytes)} of artifacts`] : counts;
}

// detailsOf lists what a change sets as {field, value} or {field, before, after}, for everything
// but a delete.
export function detailsOf(r) {
  if (r.kind.endsWith('.delete')) return [];
  return r.events.flatMap((e) => {
    const d = e.data ?? {};
    if (e.action === 'role.assign' || e.action === 'role.revoke') {
      return [{ field: e.action === 'role.assign' ? 'Gives the role' : 'Takes away the role', value: `${d.role}${d.project ? ` in ${d.project}` : ', everywhere'}` }];
    }
    const diff = changes(e).map(({ field, kind, before, after }) => (kind === 'added' ? { field, value: after } : { field, before, after }));
    return [...diff, ...fields(e).filter((f) => f.value !== r.name && f.value !== '(not set)')].map(({ name, ...x }) => ({ field: name, ...x }));
  });
}

// needed says how many approvals a pending request still waits for.
export function needed(r) {
  const left = r.minApprovals - r.approvals;
  return `${left} more ${left === 1 ? 'approval' : 'approvals'} needed`;
}

const STATUS = {
  pending: ['Waiting', 'held'],
  done: ['Done', 'succeeded'],
  rejected: ['Rejected', 'failed'],
  canceled: ['Withdrawn', 'canceled'],
  expired: ['Expired', 'skipped'],
};
export function requestStatus(status) {
  const [label, lamp] = STATUS[status] ?? [status, 'unknown'];
  return { label, lamp };
}

// decides is true when the user may approve requests. Only a global role gives that.
export const decides = (effective) => Boolean(effective.global['requests.approve']);

// kindOfCall names the kind of a call, from the calls the server lists with each kind.
export function kindOfCall(available, method, path) {
  const at = path.split('?')[0].split('/');
  const fits = (call) => {
    const [m, pattern] = call.split(' ');
    const want = pattern.split('/');
    return m === method && want.length === at.length && want.every((w, i) => w.startsWith('{') || w === at[i]);
  };
  return Object.keys(available).find((k) => available[k].some(fits));
}

// approvalOf says how many other people must approve a change of kind under the settings d: 0 when
// approval is on but nobody else can give it, null when the kind needs none.
export const approvalOf = (d, kind) => (d.approvals > 0 && d.kinds.includes(kind) ? Math.min(d.approvals, d.otherApprovers) : null);

// secretOf names what the change of a kind can answer once: a one-time password, a token or nothing.
export const secretOf = (kind) => (['user.create', 'user.roles', 'user.signin', 'user.password'].includes(kind) ? 'one-time password' : kind === 'regtoken.save' ? 'token' : '');
