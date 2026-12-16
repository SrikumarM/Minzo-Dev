// SPDX-License-Identifier: Apache-2.0
//
// Words of the delete requests (ADR 0069): what a request deletes, what goes with it and how it
// ended. Pure: node --test loads it.
import { bytes } from './run.js';

const KINDS = {
  project: ['project', 'Projects'],
  pipeline: ['pipeline', 'Pipelines'],
  environment: ['environment', 'Environments'],
  pool: ['pool', 'Pools'],
  connection: ['connection', 'Connections'],
  variablegroup: ['variable group', 'Variable groups'],
  securefile: ['secure file', 'Secure files'],
  templatelibrary: ['template library', 'Template libraries'],
};
export const kindWord = (kind) => KINDS[kind]?.[0] ?? kind;
export const kindLabel = (kind) => KINDS[kind]?.[1] ?? kind;

// FACTS are the counts of a request's details worth reading before a decision, in reading order.
const FACTS = [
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

// facts says what goes with the object, such as ["3 pipelines", "12 runs", "46.0 MB of artifacts"]:
// the counts the server took when the delete was asked for, the zeros left out.
export function facts(details = {}) {
  const counts = FACTS.filter(([k]) => details[k] > 0).map(([k, word]) => `${details[k]} ${word}${details[k] === 1 ? '' : 's'}`);
  return details.artifactBytes > 0 ? [...counts, `${bytes(details.artifactBytes)} of artifacts`] : counts;
}

// needed says how many approvals a pending request still waits for.
export function needed(r) {
  const left = r.minApprovals - r.approvals;
  return `${left} more ${left === 1 ? 'approval' : 'approvals'} needed`;
}

const STATUS = {
  pending: ['Waiting', 'held'],
  deleted: ['Deleted', 'succeeded'],
  rejected: ['Rejected', 'failed'],
  canceled: ['Withdrawn', 'canceled'],
  expired: ['Expired', 'skipped'],
};
export function requestStatus(status) {
  const [label, lamp] = STATUS[status] ?? [status, 'unknown'];
  return { label, lamp };
}

// decidesDeletes is true when the user may approve deletes anywhere, globally or in one project.
export const decidesDeletes = (effective) => [effective.global, ...Object.values(effective.projects)].some((g) => g['deletions.approve']);

// The DELETE calls that can need approval; the kinds are the server's (deleteKinds).
const PATHS = [
  [/^\/api\/projects\/[^/]+$/, 'project'],
  [/^\/api\/projects\/[^/]+\/pipelines\/[^/]+$/, 'pipeline'],
  [/^\/api\/environments\/[^/]+$/, 'environment'],
  [/^\/api\/pools\/[^/]+$/, 'pool'],
  [/^\/api\/connections\/[^/]+$/, 'connection'],
  [/^\/api\/variable-groups\/[^/]+$/, 'variablegroup'],
  [/^\/api\/secure-files\/[^/]+$/, 'securefile'],
  [/^\/api\/templates\/[^/]+$/, 'templatelibrary'],
];
export const kindOfPath = (path) => PATHS.find(([re]) => re.test(path))?.[1];

// approvalOf says how many other people must approve a delete of kind under the settings d: 0 when
// approval is on but nobody else can give it, null when the kind needs none.
export const approvalOf = (d, kind) => (d.approvals > 0 && d.kinds.includes(kind) ? Math.min(d.approvals, d.otherApprovers) : null);
