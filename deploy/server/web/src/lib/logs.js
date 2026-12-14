// SPDX-License-Identifier: Apache-2.0
//
// Log-line logic for the log viewer: kinds, groups, search, anchors and the job header. A line is
// only ever rendered as text.
import { settings } from './prefs.js';
import { clockOpts, elapsed, zone } from './time.js';

// parseCursor reads an SSE event id "<stepSeq>:<lineNo>", or returns null.
export function parseCursor(id) {
  const m = /^(\d+):(\d+)$/.exec(id);
  return m ? { step: Number(m[1]), line: Number(m[2]) } : null;
}

const KINDS = new Set(['error', 'warning', 'section', 'command', 'debug', 'group', 'endgroup']);

// the line the agent writes when a dispatch reaches its line cap (protocol.MaxDispatchLines)
const CAP = /^\[the log ends here: /;

// Terminal escape sequences test runners and build tools colour their output with (CSI such as
// ESC[90m and ESC[22m, and OSC titles and links): the log view shows the text without them; View raw
// log keeps them. shortcut: colours are dropped, not rendered; render SGR colours if people miss them.
// eslint-disable-next-line no-control-regex
const ANSI = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g;

// Tool output that reads as an error or a warning without a ##[...] prefix: compiler and MSBuild
// diagnostics ("error NU1903:", "warning CS0168:"), "Error:"/"fatal:" messages, upper-case ERROR or
// WARN tokens (docker, npm) and "Failed to ..." lines. Matched case-sensitively, so "0 errors" or
// "onerror" stay plain. shortcut: a heuristic; a tool that prints these words in a passing line is
// tinted too, tune the patterns when one is reported.
const ERROR_LIKE = /(?:\b[Ee]rror|\bfatal)(?: [A-Z]+\d+)?:|\bERROR\b|\bnpm ERR!|\bFailed to \w/;
const WARNING_LIKE = /\b[Ww]arning(?: [A-Z]+\d+)?:|\bWARN(?:ING)?\b/;

// lineKind picks a line's class from its ##[kind] prefix and drops the prefix; the cap marker is
// 'cap'; a line that reads as an error or a warning is 'error-like' or 'warning-like'; others are
// plain. Terminal escape sequences are removed first.
export function lineKind(raw) {
  const text = raw.replace(ANSI, '');
  const m = /^##\[([a-z]+)\]/.exec(text);
  if (m && KINDS.has(m[1])) return { kind: m[1], text: text.slice(m[0].length) };
  if (CAP.test(text)) return { kind: 'cap', text };
  if (ERROR_LIKE.test(text)) return { kind: 'error-like', text };
  return { kind: WARNING_LIKE.test(text) ? 'warning-like' : 'plain', text };
}

const MAX_DEPTH = 4; // groups nest this deep; a deeper ##[group] shows as a plain heading
const AUTO_COLLAPSE = 15; // a group with more lines than this starts collapsed

// parseGroups folds one step's lines into a tree. A node is {type: 'line', line, kind, text, depth}
// or {type: 'group', key (the header's lineNo), line, title, children, count (lines inside, nested
// ones included), path (keys of the groups around it), depth, unclosed}. ##[endgroup] lines are
// dropped; a group still open at the end of the step is closed there (unclosed). groups lists every
// group in document order; where maps a lineNo to the keys of the groups around it.
export function parseGroups(lines) {
  const nodes = [];
  const groups = [];
  const where = new Map();
  const stack = []; // open groups; null for a ##[group] past MAX_DEPTH, so its ##[endgroup] still pairs
  for (const line of lines) {
    const { kind, text } = lineKind(line.text);
    if (kind === 'endgroup') {
      stack.pop();
      continue;
    }
    const open = stack.filter(Boolean);
    const path = open.map((g) => g.key);
    const into = open.length ? open.at(-1).children : nodes;
    where.set(line.lineNo, path);
    for (const g of open) g.count++;
    if (kind === 'group' && open.length < MAX_DEPTH) {
      const g = { type: 'group', key: line.lineNo, line, title: text, children: [], count: 0, path, depth: path.length, unclosed: false };
      into.push(g);
      groups.push(g);
      stack.push(g);
      continue;
    }
    if (kind === 'group') stack.push(null);
    into.push({ type: 'line', line, kind, text, depth: path.length });
  }
  for (const g of stack) if (g) g.unclosed = true;
  return { nodes, groups, where };
}

// openByDefault: every group of Initialize job (seq 0) starts collapsed, as does one with more than
// AUTO_COLLAPSE lines; the newest group of a running step (live) and the groups around it stay open.
export function openByDefault(g, { seq, live, newest }) {
  if (seq === 0) return false;
  if (live && newest && (g === newest || newest.path.includes(g.key))) return true;
  return g.count <= AUTO_COLLAPSE;
}

// visibleRows is the nodes to draw, in order: every group's header, and its children while open.
export function visibleRows(nodes, isOpen) {
  const out = [];
  const walk = (list) => {
    for (const n of list) {
      out.push(n);
      if (n.type === 'group' && isOpen(n)) walk(n.children);
    }
  };
  walk(nodes);
  return out;
}

const matcher = (q, flags) => new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), flags);

// searchLines lists the lineNos whose visible text holds q, ignoring case; no q, no lines.
export function searchLines(lines, q) {
  if (!q) return [];
  const re = matcher(q, 'i');
  return lines.filter((l) => re.test(lineKind(l.text).text)).map((l) => l.lineNo);
}

// splitHits cuts text into [{text, hit}] around every case-insensitive occurrence of q.
export function splitHits(text, q) {
  if (!q) return [{ text, hit: false }];
  return text
    .split(new RegExp(`(${matcher(q, 'i').source})`, 'i'))
    .map((t, i) => ({ text: t, hit: i % 2 === 1 }))
    .filter((p) => p.text !== '');
}

// parseAnchor reads "#step=3&line=20" (and the optional "&dispatch=9" that tells apart the
// dispatches of one run) into {step, line, dispatch}, or null when there is no step.
export function parseAnchor(hash) {
  const p = new URLSearchParams(hash.replace(/^#/, ''));
  const int = (k) => (/^\d+$/.test(p.get(k) ?? '') ? Number(p.get(k)) : null);
  const step = int('step');
  if (step === null) return null;
  const line = int('line');
  return { step, line: line > 0 ? line : null, dispatch: int('dispatch') };
}

// anchorHash is parseAnchor's inverse; a missing line or dispatch is left out.
export const anchorHash = ({ step, line, dispatch }) => `#step=${step}${line ? `&line=${line}` : ''}${dispatch != null ? `&dispatch=${dispatch}` : ''}`;

// clock is an RFC 3339 time as local HH:MM:SS.mmm, or "" for a bad one.
export function clock(ts) {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return '';
  return new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3, ...clockOpts(), timeZone: zone() }).format(d);
}

// auto keeps the 12-hour clock this header always had; Preferences can choose either.
const when = (t) =>
  new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit', ...(settings.timeFormat === '24h' ? { hourCycle: 'h23' } : { hour12: true }), timeZone: zone() }).format(t);

// jobHeader is the dispatch header as the pane's first lines: Pool, Image, Agent, OS, Started and
// Duration, leaving out what the dispatch does not know. startedAt is when the agent began; queuedAt
// (the job's own start) before it by a second or more adds how long the job waited for an agent, so
// the stage's time, which counts the wait, adds up with the job's.
export function jobHeader(header, startedAt, finishedAt, now = Date.now(), queuedAt = null) {
  const waited = queuedAt && startedAt && Date.parse(startedAt) - Date.parse(queuedAt) >= 1000 ? elapsed(queuedAt, startedAt, now) : null;
  const h = header ?? {};
  const rows = [
    ['Pool', h.pool],
    ['Image', h.image],
    ['Agent', h.agent],
    ['OS', [h.os, h.arch].filter(Boolean).join('/')],
    ['Started', startedAt && when(Date.parse(startedAt)).replace(',', '')],
    ['Duration', startedAt && elapsed(startedAt, finishedAt, now)],
    ['Waited for an agent', waited],
  ];
  return rows.filter(([, v]) => v).map(([k, v]) => `${k}: ${v}`);
}

// waitLines says why a queued dispatch has no agent yet, from the timeline's wait: the agent it is
// pinned to, a pool with no enabled or online agent, every online agent busy (and with what), or
// idle agents that do not meet the job's demands; then the queue ahead of it.
export function waitLines(w) {
  if (!w) return [];
  const n = (k, one, many) => `${k} ${k === 1 ? one : many}`;
  const out = [];
  if (w.pinned) out.push(`Waiting for agent ${w.pinned} of pool ${w.pool}.`);
  else if (w.agents === 0) out.push(`Waiting: pool ${w.pool} has no enabled agent.`);
  else if (w.online === 0) out.push(`Waiting: no agent of pool ${w.pool} is online (${n(w.agents, 'agent', 'agents')} enabled).`);
  else if (w.busy.length >= w.online) out.push(`Waiting for a free agent of pool ${w.pool}: ${w.online === 1 ? 'its online agent is' : `all ${w.online} online agents are`} busy.`);
  else out.push(`Waiting for an agent of pool ${w.pool} that meets this job's demands (${n(w.online - w.busy.length, 'idle agent', 'idle agents')} online).`);
  for (const b of w.busy) out.push(b.runId ? `${b.agent} is running ${b.pipeline} #${b.buildNumber}` : `${b.agent} is running a job of another project`);
  if (w.ahead > 0) out.push(`${n(w.ahead, 'job is', 'jobs are')} ahead of this one in the queue.`);
  return out;
}

// jobIssues lists the errors and warnings of a job and of its dispatch's steps as {type, message,
// seq, step}; seq and step are left out for an issue of the job itself.
export function jobIssues(job, dispatch) {
  const keep = (i) => i.type === 'error' || i.type === 'warning';
  const own = (job.issues ?? []).filter(keep).map((i) => ({ type: i.type, message: i.message }));
  const steps = dispatch.steps.flatMap((s) => (s.issues ?? []).filter(keep).map((i) => ({ type: i.type, message: i.message, seq: s.seq, step: s.name })));
  return [...own, ...steps];
}

// capLines keeps the newest `cap` lines of a step, so the paged reader bounds its memory the way
// the live stream does (TD-90) instead of growing without limit as pages are read (O(n^2) render).
// existing is what is loaded, incoming the page just read; the forward-paged reader keeps the most
// recent `cap`. dropped is sticky: once a cut threw lines away it stays set through later pages, so
// the "earlier lines were dropped" notice does not flicker off.
export function capLines(existing, incoming, cap, prevDropped = false) {
  const all = existing.concat(incoming);
  return { lines: all.slice(-cap), dropped: prevDropped || all.length > cap };
}

// pageGate dedupes paged log reads so one cursor is fetched once. take marks a (step, cursor) in
// flight and returns false when it already is, so two loads of the same page in one commit (the
// goal-seek walk and a "Load more" click) cannot both fetch and append it (C1); a ref holds the
// gate, not render state, which only refreshes on render. release frees the key on settle, an
// error included so a retry can run. null (the first page, via ensure) and undefined (a retry of a
// failed first page, via more) name the same page, so they share one key.
export function pageGate() {
  const inflight = new Set();
  const key = (seq, cursor) => `${seq}:${cursor ?? ''}`;
  return {
    take: (seq, cursor) => {
      const k = key(seq, cursor);
      if (inflight.has(k)) return false;
      inflight.add(k);
      return true;
    },
    release: (seq, cursor) => inflight.delete(key(seq, cursor)),
  };
}
