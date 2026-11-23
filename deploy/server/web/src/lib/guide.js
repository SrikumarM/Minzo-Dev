// SPDX-License-Identifier: Apache-2.0
//
// The Guide home's rules (plan R50): text search over a task's name and purpose, and the
// grouping by category. Tasks arrive from GET /api/guide in the
// README's order, so first appearance is README order. Pure: no DOM, so node --test loads it.

// filterTasks keeps the tasks whose name or purpose holds text (any case).
export function filterTasks(tasks, { text = '' }) {
  const q = text.trim().toLowerCase();
  return tasks.filter((t) => !q || t.name.toLowerCase().includes(q) || t.purpose.toLowerCase().includes(q));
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

// plain is the text of a page's inlines without their markup, such as a table's accessible name.
export const plain = (inlines = []) => inlines.map((i) => (i.text ?? '') + plain(i.children)).join('');
