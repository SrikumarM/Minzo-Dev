// SPDX-License-Identifier: Apache-2.0
//
// The Guide home's rules (plan R50, R51): text search over a task's name and purpose, the tier and
// availability filters, and the grouping by category. Tasks arrive from GET /api/guide in the
// README's order, so first appearance is README order. Pure: no DOM, so node --test loads it.

// The tiers in the order of the README's Tiers table; a tier it does not name sorts last.
const TIER_ORDER = ['T1', 'T2', 'T3', 'Cloud', 'Svc', 'Gated', 'Dep'];
const rank = (tier) => (TIER_ORDER.includes(tier) ? TIER_ORDER.indexOf(tier) : TIER_ORDER.length);

// status is what the Guide shows for a task (R51): Available when the server has its manifest.
export const status = (task) => (task.available ? 'Available' : `Not in v1: ${task.tierMeaning}`);

// filterTasks keeps the tasks whose name or purpose holds text (any case), of tier when set, and
// available ('yes') or not ('no') when set.
export function filterTasks(tasks, { text = '', tier = '', available = '' }) {
  const q = text.trim().toLowerCase();
  return tasks.filter(
    (t) =>
      (!q || t.name.toLowerCase().includes(q) || t.purpose.toLowerCase().includes(q)) &&
      (!tier || t.tier === tier) &&
      (!available || t.available === (available === 'yes')),
  );
}

// byCategory groups tasks as [{category, tasks}], categories and tasks in the order given.
export function byCategory(tasks) {
  const groups = new Map();
  for (const t of tasks) {
    if (!groups.has(t.category)) groups.set(t.category, []);
    groups.get(t.category).push(t);
  }
  return [...groups].map(([category, list]) => ({ category, tasks: list }));
}

// tiers lists each tier the tasks use once, with its README meaning, for the tier filter.
export function tiers(tasks) {
  const seen = new Map(tasks.map((t) => [t.tier, t.tierMeaning]));
  return [...seen].sort((a, b) => rank(a[0]) - rank(b[0])).map(([tier, meaning]) => ({ tier, meaning }));
}

// plain is the text of a page's inlines without their markup, such as a table's accessible name.
export const plain = (inlines = []) => inlines.map((i) => (i.text ?? '') + plain(i.children)).join('');
