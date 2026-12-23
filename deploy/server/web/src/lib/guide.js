// SPDX-License-Identifier: Apache-2.0
//
// The Guide's rules (plan R50): text search over a task's name and purpose, the category filter and
// grouping, and a page's outline and neighbours. Tasks arrive from GET /api/guide in the
// README's order, so first appearance is README order. Pure: no DOM, so node --test loads it.

// filterTasks keeps the tasks of category ('' for all) whose name or purpose holds text (any case).
export function filterTasks(tasks, { text = '', category = '' }) {
  const q = text.trim().toLowerCase();
  return tasks.filter((t) => (!category || t.category === category) && (!q || t.name.toLowerCase().includes(q) || t.purpose.toLowerCase().includes(q)));
}

// hits splits s into [{text, hit}] around every place q stands in it (any case), to mark them.
export function hits(s, q) {
  const find = q.trim().toLowerCase();
  const low = s.toLowerCase();
  if (!find || low.length !== s.length) return [{ text: s, hit: false }]; // a letter whose lower case is longer would shift the marks
  const out = [];
  let from = 0;
  for (let at = low.indexOf(find); at >= 0; at = low.indexOf(find, from)) {
    if (at > from) out.push({ text: s.slice(from, at), hit: false });
    from = at + find.length;
    out.push({ text: s.slice(at, from), hit: true });
  }
  if (from < s.length) out.push({ text: s.slice(from), hit: false });
  return out;
}

// outline is the page's level 2 headings, [{id, text, subs}], each with its level 3 ones in subs.
export function outline(blocks = []) {
  const out = [];
  for (const b of blocks) {
    if (b.type !== 'heading' || !b.id || b.level > 3) continue;
    const item = { id: b.id, text: plain(b.inlines), subs: [] };
    if (b.level === 3 && out.length) out.at(-1).subs.push(item);
    else out.push(item);
  }
  return out;
}

// neighbours is [previous, next] of page in its own list: its category's tasks, or the page tree's
// documentation pages, which run on from one section into the next.
export function neighbours({ tasks, sections }, page) {
  const task = tasks.find((t) => t.page === page);
  const list = task ? tasks.filter((t) => t.category === task.category) : sections.flatMap((s) => s.pages);
  const i = list.findIndex((x) => x.page === page);
  return i < 0 ? [undefined, undefined] : [list[i - 1], list[i + 1]];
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
