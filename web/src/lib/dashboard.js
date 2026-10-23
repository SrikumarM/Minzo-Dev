// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Dashboard (docs/web-ui.md section 3) and the run page's approvals, and the
// list reader every screen uses.
import { span } from './time.js';
import { path } from './run.js';
import { api } from './api.js';

// allPages reads every page of a list route through get (lib/api.js api), 200 items at a time.
export async function allPages(get, path) {
  const items = [];
  let cursor = null;
  do {
    const page = await get(`${path}${path.includes('?') ? '&' : '?'}limit=200${cursor ? '&cursor=' + encodeURIComponent(cursor) : ''}`);
    items.push(...page.items);
    cursor = page.nextCursor;
  } while (cursor);
  return items;
}

// everyPage reads every page of a list route, in the list answer's shape.
export const everyPage = (path) => allPages(api, path).then((items) => ({ items, nextCursor: null }));

// firstErrorText reads a failing pipeline's firstError as "stage > job > step: message"; a
// compile failure has no stage, and a job that failed before any step has no step.
export function firstErrorText(e) {
  if (!e) return '';
  const where = path(e.stage, e.job, e.step);
  return where ? `${where}: ${e.message}` : e.message;
}

// expiry is the time left on a pending approval, and soon under one hour (the warning style).
export function expiry(iso, now = Date.now()) {
  const s = (Date.parse(iso) - now) / 1000;
  return { text: s > 0 ? `Expires in ${span(s)}` : 'Expiring now', soon: s < 3600 };
}

// offlineTargets lists each enabled offline agent among the environments' resources once, by name,
// with every environment it is a target of. lists is [{environment, resources}].
export function offlineTargets(lists) {
  const byAgent = new Map();
  for (const { environment, resources } of lists) {
    for (const r of resources) {
      if (!r.enabled || r.agentStatus !== 'offline') continue;
      if (!byAgent.has(r.agentId)) byAgent.set(r.agentId, { agentId: r.agentId, name: r.name, environments: [] });
      byAgent.get(r.agentId).environments.push(environment);
    }
  }
  return [...byAgent.values()].sort((a, b) => a.name.localeCompare(b.name));
}

const STATUS = {
  pending: ['Pending approval', 'held'],
  approved: ['Approved', 'succeeded'],
  rejected: ['Rejected', 'failed'],
  expired: ['Expired', 'skipped'],
  canceled: ['Canceled', 'canceled'],
};

// approvalStatus is an approval's label and lamp (an Icon name).
export function approvalStatus(status) {
  const [label, lamp] = STATUS[status] ?? [status, 'unknown'];
  return { label, lamp };
}
