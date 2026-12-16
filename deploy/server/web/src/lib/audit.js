// SPDX-License-Identifier: Apache-2.0
//
// Pure helpers for the Audit log's explorer (docs/web-ui.md section 15, ADR 0046): the numbered-page
// list, the details of an event as fields or as a before/after diff, the quick date ranges and the
// CSV export. The server applies the field filters and the free-text search (store.CountAudit).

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

// shown is a value as a cell reads it: a string as it is, anything else as compact JSON.
export const shown = (v) => (v === undefined ? '' : typeof v === 'string' ? v : JSON.stringify(v));

// flatten lists the leaves of a document by dotted path; an array or an empty object is one leaf.
export function flatten(value, prefix = '') {
  if (!plain(value) || Object.keys(value).length === 0) return [{ path: prefix, value }];
  return Object.entries(value).flatMap(([k, v]) => flatten(v, prefix ? `${prefix}.${k}` : k));
}

const PAIRS = [
  ['old', 'new'],
  ['before', 'after'],
];

// auditDetails reads an event's data as {diff, fields}. When data holds an old/new (or
// before/after) pair, diff lists each leaf that differs as {path, kind: changed | added | removed,
// before, after} (null otherwise) and fields lists the rest of the data; without a pair fields lists
// all of it. A pair of values that are not objects (two lists) is one row with the path "value".
export function auditDetails(data) {
  if (!plain(data)) return { diff: null, fields: [] };
  const pair = PAIRS.find(([a, b]) => a in data && b in data);
  if (!pair) return { diff: null, fields: flatten(data).filter((f) => f.path) };
  const [a, b] = pair;
  const side = (v) => new Map(flatten(v).map((f) => [f.path || 'value', f.value]));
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

// matches keeps an event whose actor, action, target type or target id holds every word of q,
// without regard to case, as the live log's search does. The Audit log's Load view filters a
// backup's rows with it in the browser.
export function matches(e, q) {
  const hay = [e.actor ?? 'system', e.action, e.targetType, e.targetId].join(' ').toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}
