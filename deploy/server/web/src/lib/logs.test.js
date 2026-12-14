// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { parseCursor, lineKind, parseGroups, openByDefault, visibleRows, searchLines, splitHits, parseAnchor, anchorHash, clock, jobHeader, jobIssues, capLines, pageGate, waitLines } from './logs.js';

const L = (...texts) => texts.map((text, i) => ({ stepSeq: 1, lineNo: i + 1, ts: '2026-10-20T08:41:02.120Z', text }));

test('parseCursor reads <stepSeq>:<lineNo> and refuses anything else', () => {
  assert.deepEqual(parseCursor('3:41'), { step: 3, line: 41 });
  for (const id of ['3', 'a:1', '-1:2', '3:41:1', '']) assert.equal(parseCursor(id), null, id);
});

test('lineKind classes ##[...] lines and hides the prefix', () => {
  assert.deepEqual(lineKind('##[error]exit code 1'), { kind: 'error', text: 'exit code 1' });
  assert.deepEqual(lineKind('##[section]Deploy to IIS'), { kind: 'section', text: 'Deploy to IIS' });
  assert.deepEqual(lineKind('##[nope]x'), { kind: 'plain', text: '##[nope]x' });
  assert.equal(lineKind('[the log ends here: this job reached its limit of 1,000,000 log lines]').kind, 'cap');
});

test('markup comes back unchanged as text', () => {
  assert.deepEqual(lineKind('<img src=x onerror=alert(1)>'), { kind: 'plain', text: '<img src=x onerror=alert(1)>' });
});

test('parseGroups nests groups and drops ##[endgroup] lines', () => {
  const { nodes, groups, where } = parseGroups(L('before', '##[group]outer', 'a', '##[group]inner', 'b', '##[endgroup]', 'c', '##[endgroup]', 'after'));
  assert.deepEqual(nodes.map((n) => n.type), ['line', 'group', 'line']);
  const [outer, inner] = groups;
  assert.equal(outer.title, 'outer');
  assert.deepEqual(outer.children.map((n) => n.type), ['line', 'group', 'line']);
  assert.equal(outer.count, 4); // a, the inner header, b and c
  assert.equal(inner.count, 1);
  assert.deepEqual(inner.path, [2]);
  assert.equal(inner.depth, 1);
  assert.deepEqual(where.get(5), [2, 4]); // b sits in inner, inside outer
  assert.equal(where.has(6), false); // the ##[endgroup] line is gone
  assert.equal(outer.unclosed || inner.unclosed, false);
});

test('a group still open at the end of the step closes there', () => {
  const { nodes, groups } = parseGroups(L('##[group]a', 'x', '##[group]b', 'y'));
  assert.equal(nodes.length, 1);
  assert.deepEqual(groups.map((g) => g.unclosed), [true, true]);
  assert.equal(groups[0].children.at(-1).children[0].text, 'y');
});

test('a stray ##[endgroup] is ignored', () => {
  assert.deepEqual(parseGroups(L('##[endgroup]', 'x')).nodes.map((n) => n.text), ['x']);
});

test('groups nest 4 deep; a fifth shows as a plain heading and its ##[endgroup] still pairs', () => {
  const t = parseGroups(L('##[group]1', '##[group]2', '##[group]3', '##[group]4', '##[group]5', 'deep', '##[endgroup]', 'in4', '##[endgroup]', '##[endgroup]', '##[endgroup]', '##[endgroup]', 'out'));
  assert.equal(t.groups.length, 4);
  const g4 = t.groups[3];
  assert.deepEqual(g4.children.map((c) => [c.type, c.kind, c.text]), [['line', 'group', '5'], ['line', 'plain', 'deep'], ['line', 'plain', 'in4']]);
  assert.deepEqual(t.nodes.map((n) => n.text ?? n.title), ['1', 'out']);
});

test('openByDefault: over 15 lines and Initialize job start collapsed, the newest group of a running step stays open', () => {
  const body = Array.from({ length: 16 }, (_, i) => `l${i}`);
  const big = parseGroups(L('##[group]big', ...body, '##[endgroup]', '##[group]small', 'x', '##[endgroup]'));
  const [bigG, small] = big.groups;
  assert.equal(bigG.count, 16);
  const ctx = { seq: 2, live: false, newest: small };
  assert.equal(openByDefault(bigG, ctx), false);
  assert.equal(openByDefault(small, ctx), true);
  assert.equal(openByDefault(small, { ...ctx, seq: 0 }), false); // Initialize job
  const exact = parseGroups(L('##[group]g', ...body.slice(0, 15), '##[endgroup]')).groups[0];
  assert.equal(openByDefault(exact, ctx), true); // 15 lines still start open
  const run = parseGroups(L('##[group]old', ...body, '##[endgroup]', '##[group]new', ...body));
  const [old, fresh] = run.groups;
  assert.equal(openByDefault(fresh, { seq: 2, live: true, newest: fresh }), true);
  assert.equal(openByDefault(fresh, { seq: 2, live: false, newest: fresh }), false);
  assert.equal(openByDefault(old, { seq: 2, live: true, newest: fresh }), false);
  const nested = parseGroups(L('##[group]outer', ...body, '##[group]inner', ...body)).groups;
  assert.equal(openByDefault(nested[0], { seq: 2, live: true, newest: nested[1] }), true); // the groups around the newest stay open
});

test('visibleRows draws a closed group as its header only', () => {
  const { nodes } = parseGroups(L('a', '##[group]g', 'b', '##[group]h', 'c', '##[endgroup]', '##[endgroup]', 'd'));
  const label = (n) => n.text ?? n.title;
  assert.deepEqual(visibleRows(nodes, () => true).map(label), ['a', 'g', 'b', 'h', 'c', 'd']);
  assert.deepEqual(visibleRows(nodes, () => false).map(label), ['a', 'g', 'd']);
  assert.deepEqual(visibleRows(nodes, (g) => g.title === 'g').map(label), ['a', 'g', 'b', 'h', 'd']);
});

test('searchLines finds lines by visible text, ignoring case and prefixes', () => {
  const lines = L('Hello World', '##[error]hello again', '##[error]nothing', 'a.b(c)');
  assert.deepEqual(searchLines(lines, 'hello'), [1, 2]);
  assert.deepEqual(searchLines(lines, 'error'), []); // the prefix is not text
  assert.deepEqual(searchLines(lines, 'a.b(c)'), [4]); // no regular expression meaning
  assert.deepEqual(searchLines(lines, ''), []);
});

test('splitHits marks every occurrence', () => {
  assert.deepEqual(splitHits('Foo foo bar', 'foo'), [{ text: 'Foo', hit: true }, { text: ' ', hit: false }, { text: 'foo', hit: true }, { text: ' bar', hit: false }]);
  assert.deepEqual(splitHits('x', 'y'), [{ text: 'x', hit: false }]);
  assert.deepEqual(splitHits('1+1=2', '1+1'), [{ text: '1+1', hit: true }, { text: '=2', hit: false }]);
  assert.deepEqual(splitHits('abc', ''), [{ text: 'abc', hit: false }]);
});

test('anchors read and write #step=N&line=M', () => {
  assert.deepEqual(parseAnchor('#step=3&line=20'), { step: 3, line: 20, dispatch: null });
  assert.deepEqual(parseAnchor('#step=0'), { step: 0, line: null, dispatch: null });
  assert.deepEqual(parseAnchor('#step=2&line=5&dispatch=91'), { step: 2, line: 5, dispatch: 91 });
  for (const h of ['', '#', '#line=4', '#step=x', '#step=-1', '#artifacts']) assert.equal(parseAnchor(h), null, h);
  assert.equal(parseAnchor('#step=1&line=0').line, null);
  for (const a of [{ step: 3, line: 20, dispatch: null }, { step: 0, line: null, dispatch: null }, { step: 2, line: 5, dispatch: 91 }]) {
    assert.deepEqual(parseAnchor(anchorHash(a)), a);
  }
  assert.equal(anchorHash({ step: 3, line: 20 }), '#step=3&line=20');
});

test('clock formats a time of day and refuses a bad one', () => {
  assert.match(clock('2026-10-20T08:41:02.120Z'), /^\d\d:\d\d:\d\d\.120$/);
  assert.equal(clock('nope'), '');
});

test('jobHeader lists what the dispatch knows', () => {
  const h = { pool: 'linux', agent: 'agent-1', os: 'linux', arch: 'amd64', image: 'node:22' };
  const rows = jobHeader(h, '2026-10-15T10:00:00Z', '2026-10-15T10:00:09Z');
  assert.deepEqual(rows.slice(0, 4), ['Pool: linux', 'Image: node:22', 'Agent: agent-1', 'OS: linux/amd64']);
  assert.match(rows[4], /^Started: 15 Oct /);
  assert.equal(rows[5], 'Duration: 9 s');
  assert.deepEqual(jobHeader(null, null, null), []);
  assert.deepEqual(jobHeader({ pool: 'p' }, null, null), ['Pool: p']);
});

test('jobIssues joins job and step errors and warnings', () => {
  const job = { issues: [{ type: 'error', message: 'job failed' }, { type: 'info', message: 'x' }] };
  const d = { steps: [{ seq: 1, name: 'Build', issues: [{ type: 'warning', message: 'slow' }] }, { seq: 2, name: 'Test' }] };
  assert.deepEqual(jobIssues(job, d), [{ type: 'error', message: 'job failed' }, { type: 'warning', message: 'slow', seq: 1, step: 'Build' }]);
});

const nums = (ls) => ls.map((l) => l.lineNo);

test('capLines keeps the newest cap lines and sets dropped once a page is cut', () => {
  const page = (from, n) => Array.from({ length: n }, (_, i) => ({ stepSeq: 1, lineNo: from + i, text: 'x' }));
  const under = capLines(page(1, 3), page(4, 2), 10);
  assert.deepEqual(nums(under.lines), [1, 2, 3, 4, 5]);
  assert.equal(under.dropped, false);
  const over = capLines(page(1, 8), page(9, 5), 10);
  assert.deepEqual(nums(over.lines), [4, 5, 6, 7, 8, 9, 10, 11, 12, 13], 'the oldest are dropped, the newest cap kept');
  assert.equal(over.dropped, true);
  // dropped is sticky: a later page that fits under the cap on its own does not clear the flag
  const after = capLines(over.lines, page(14, 1), 10, over.dropped);
  assert.equal(after.dropped, true);
  assert.equal(capLines([], page(1, 2), 10).dropped, false);
});

test('pageGate fetches each cursor once and frees it on release, first page key shared by null/undefined', () => {
  const g = pageGate();
  assert.equal(g.take(2, null), true);
  assert.equal(g.take(2, null), false, 'a second take while in flight is refused');
  assert.equal(g.take(2, undefined), false, 'undefined (a first-page retry) is the same page as null');
  assert.equal(g.take(2, 'c2'), true, 'a different cursor is its own key');
  assert.equal(g.take(3, null), true, 'a different step is its own key');
  g.release(2, null);
  assert.equal(g.take(2, undefined), true, 'released, so a retry of the first page runs');
});

test('lineKind tints tool output that reads as an error or a warning', () => {
  const kind = (t) => lineKind(t).kind;
  for (const t of [
    "#10 13.41 /src/NotifyApi.csproj : error NU1903: Warning As Error: Package 'X' 10.0.2 has a known high severity vulnerability",
    '#10 ERROR: process "/bin/sh -c dotnet publish" did not complete successfully: exit code: 1',
    'ERROR: failed to solve: process did not complete successfully',
    '12.03   Failed to restore /src/libs/LgSip.Hosting.csproj (in 9.08 sec).',
    'Error: Cannot find module x',
    'fatal: not a git repository',
    'npm ERR! code ELIFECYCLE',
    'Program.cs(3,1): error CS1002: ; expected',
  ]) assert.equal(kind(t), 'error-like', t);
  for (const t of ['Program.cs(4,9): warning CS0168: unused', 'npm WARN deprecated x@1', 'Warning: no tests ran']) assert.equal(kind(t), 'warning-like', t);
  for (const t of ['Build succeeded. 0 Warning(s) 0 Error(s)', 'no errors found', 'img onerror handler', 'Tests: 12 passed, 0 failed', 'set -e; echo done'])
    assert.equal(kind(t), 'plain', t);
  assert.equal(kind('##[error]boom'), 'error');
});

test('lineKind drops terminal colour codes, so vitest output reads as text', () => {
  const line = '\x1b[90mstderr\x1b[2m | src/profile.test.tsx\x1b[2m > \x1b[22m\x1b[2mmasked fields\x1b[22m\x1b[39m';
  assert.deepEqual(lineKind(line), { kind: 'plain', text: 'stderr | src/profile.test.tsx > masked fields' });
  assert.deepEqual(lineKind('\x1b[31m##[error]boom\x1b[0m'), { kind: 'error', text: 'boom' });
  assert.equal(lineKind('\x1b]8;;https://x.test\x07link\x1b]8;;\x07').text, 'link');
});

test('waitLines says why a queued job has no agent', () => {
  const busy = [{ agent: 'vm-1', runId: 7, buildNumber: '20261209.7', pipeline: 'lg-sip-web' }, { agent: 'vm-2' }];
  assert.deepEqual(waitLines({ pool: 'linux', agents: 2, online: 2, ahead: 1, busy }), [
    'Waiting for a free agent of pool linux: all 2 online agents are busy.',
    'vm-1 is running lg-sip-web #20261209.7',
    'vm-2 is running a job of another project',
    '1 job is ahead of this one in the queue.',
  ]);
  assert.deepEqual(waitLines({ pool: 'linux', agents: 3, online: 0, ahead: 0, busy: [] }), ['Waiting: no agent of pool linux is online (3 agents enabled).']);
  assert.deepEqual(waitLines({ pool: 'linux', agents: 2, online: 2, ahead: 0, busy: [] }), ["Waiting for an agent of pool linux that meets this job's demands (2 idle agents online)."]);
  assert.deepEqual(waitLines(undefined), []);
});

test('jobHeader adds the wait for an agent when the job started before its first step', () => {
  const rows = jobHeader(null, '2026-12-09T10:03:20Z', '2026-12-09T10:03:21Z', Date.now(), '2026-12-09T10:00:00Z');
  assert.equal(rows.at(-1), 'Waited for an agent: 3 min 20 s');
  assert.ok(!jobHeader(null, '2026-12-09T10:00:00.400Z', null, Date.now(), '2026-12-09T10:00:00Z').some((r) => r.startsWith('Waited')));
});
