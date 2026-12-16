// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { actorLabel, auditCsv, auditDetails, changes, facts, flatten, label, localInput, matches, pageList, program, route, sentence, shown, who } from './audit.js';

const ev = (over = {}) => ({ id: 7, at: '2026-11-02T09:05:00Z', actor: 'dev.tan', action: 'pipeline.update', targetType: 'pipeline', targetId: '12', data: { project: 'web' }, ...over });

test('pageList prints every page when few, and elides runs around the current page when many', () => {
  assert.deepEqual(pageList(1, 1), []); // one page: no pager
  assert.deepEqual(pageList(1, 3), [1, 2, 3]);
  assert.deepEqual(pageList(1, 10), [1, 2, '…', 10]);
  assert.deepEqual(pageList(5, 10), [1, '…', 4, 5, 6, '…', 10]);
  assert.deepEqual(pageList(10, 10), [1, '…', 9, 10]);
});

test('flatten gives one leaf per dotted path and keeps lists and empty objects whole', () => {
  assert.deepEqual(flatten({ a: 1, b: { c: 'x', d: [1, 2] }, e: {} }), [
    { path: 'a', value: 1 },
    { path: 'b.c', value: 'x' },
    { path: 'b.d', value: [1, 2] },
    { path: 'e', value: {} },
  ]);
});

test('an old/new pair becomes a diff of the leaves that differ, the rest stay fields', () => {
  const d = auditDetails({
    project: 'web',
    old: { name: 'a', yamlPath: 'ci.yml', branch: 'main' },
    new: { name: 'b', yamlPath: 'ci.yml', extra: true },
  });
  assert.deepEqual(d.diff, [
    { path: 'name', kind: 'changed', before: 'a', after: 'b' },
    { path: 'branch', kind: 'removed', before: 'main', after: undefined },
    { path: 'extra', kind: 'added', before: undefined, after: true },
  ]);
  assert.deepEqual(d.fields, [{ path: 'project', value: 'web' }]);
});

test('two lists are one diff row, and before/after work like old/new', () => {
  assert.deepEqual(auditDetails({ old: [1, 2], new: [1] }).diff, [{ path: 'value', kind: 'changed', before: [1, 2], after: [1] }]);
  assert.equal(auditDetails({ before: 'abc', after: 'abc' }).diff.length, 0);
  assert.equal(auditDetails({ before: 'abc', after: 'abd' }).diff[0].path, 'value');
});

test('data without a pair, and no data, have no diff', () => {
  assert.deepEqual(auditDetails({ role: 'admin', old: 1 }), { diff: null, fields: [{ path: 'role', value: 'admin' }, { path: 'old', value: 1 }] });
  assert.deepEqual(auditDetails(null), { diff: null, fields: [] });
});

test('shown and label read as words', () => {
  assert.deepEqual([undefined, null, '', true, false, 0, [], ['a', 'b'], { a: 1 }, 'x'].map(shown), ['(not set)', '(not set)', '(not set)', 'yes', 'no', '0', '(none)', 'a, b', '{"a":1}', 'x']);
  assert.deepEqual(['defaultBranch', 'yamlPath', 'requireSso', 'kept.retained_runs'].map(label), ['Default branch', 'YAML path', 'Require SSO', 'Kept retained runs']);
});

test('changes reads a diff for a person, and keeps the names of variables and permissions', () => {
  assert.deepEqual(changes(ev({ data: { old: { branch: 'main', tag: 'a' }, new: { branch: 'dev', autoRun: true } } })), [
    { field: 'Branch', kind: 'changed', before: 'main', after: 'dev' },
    { field: 'Tag', kind: 'removed', before: 'a', after: '(removed)' },
    { field: 'Auto run', kind: 'added', before: '(not set)', after: 'yes' },
  ]);
  assert.equal(changes(ev({ data: { old: 'a', new: 'b' } }))[0].field, 'Folder');
  assert.equal(changes(ev({ action: 'variablegroup.update', data: { old: { apiUrl: 'a' }, new: { apiUrl: 'b' } } }))[0].field, 'apiUrl');
  assert.deepEqual(
    changes(ev({ action: 'role.update', data: { name: 'B', description: 'd', before: { name: 'A', description: 'd' }, old: { 'runs.queue': 'all' }, new: {} } })).map((c) => c.field),
    ['Name', 'runs.queue'],
  );
  assert.deepEqual(changes(ev()), []);
  assert.deepEqual(changes(ev({ data: null })), []);
});

test('two versions of a list of checks compare check by check, without the ids', () => {
  const check = (id, min) => ({ id, kind: 'approval', config: { minApprovers: min } });
  assert.deepEqual(changes(ev({ action: 'environment.checks.update', data: { old: [check(1, 1)], new: [check(2, 2)] } })), [{ field: 'Approval 1 min approvers', kind: 'changed', before: '1', after: '2' }]);
  assert.deepEqual(changes(ev({ action: 'environment.checks.update', data: { old: [], new: [check(2, 2)] } })).map((c) => [c.field, c.before, c.after]), [
    ['Approval 1 kind', '(not set)', 'approval'],
    ['Approval 1 min approvers', '(not set)', '2'],
  ]);
});

test('facts leaves out what has its own place, and route tells the trusted address from the reported', () => {
  const d = { project: 'web', address: '203.0.113.9', forwardedFor: '10.20.30.7, 203.0.113.9, 10.0.0.2', userAgent: 'x', signedInWith: 'oidc', old: 1, new: 2 };
  assert.deepEqual(facts(ev({ data: d })), [
    { name: 'Project', value: 'web' },
    { name: 'Signed in with', value: 'single sign-on' },
  ]);
  assert.deepEqual(route(ev({ data: d })), [
    { address: '10.20.30.7', trusted: false, note: 'Reported by the sender' },
    { address: '203.0.113.9', trusted: true, note: 'Public address' },
    { address: '10.0.0.2', trusted: false, note: 'Proxy' },
  ]);
  // a proxy the server does not trust: the sender's own words never become the address
  assert.deepEqual(route(ev({ data: { address: '10.0.0.2', forwardedFor: '203.0.113.9' } })).map((r) => r.trusted), [false, true]);
  assert.deepEqual(route(ev()), []);
  assert.deepEqual(facts(ev({ data: null })), []);
});

test('program names browsers before the ones they pretend to be, and a program by its first word', () => {
  const win = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36';
  assert.equal(program(win), 'Chrome on Windows');
  assert.equal(program(`${win} Edg/143.0.0.0`), 'Edge on Windows');
  assert.equal(program('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1'), 'Safari on iOS');
  assert.equal(program('Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:145.0) Gecko/20100101 Firefox/145.0'), 'Firefox on macOS');
  assert.equal(program('curl/8.9.1'), 'curl 8.9.1');
  assert.equal(program(undefined), '');
});

test('sentence says what happened, and an unknown event keeps its code', () => {
  const say = (over, names) => Object.values(sentence(ev(over), names)).join('|');
  assert.equal(say({ data: { name: 'web-ci' } }), 'Changed pipeline|web-ci');
  assert.equal(say({ action: 'auth.login', targetType: 'user', targetId: '1' }), 'Signed in|');
  assert.equal(say({ action: 'auth.login_failed', data: { reason: 'unknown_user' } }), 'Failed to sign in: unknown user|');
  assert.equal(say({ action: 'run.cancel', targetType: 'run', data: { pipeline: 'web', number: 9 } }), 'Canceled run|web #9');
  assert.equal(say({ action: 'approval.approve', targetType: 'approval', data: { environment: 'prod', project: 'web' } }), 'Approved the release to|prod');
  assert.equal(say({ action: 'auth.oidc_provider_update', data: { name: 'Portal' } }), 'Changed sign-in provider|Portal');
  assert.equal(say({ action: 'user.disable', targetType: 'user', targetId: '3', data: {} }, (id) => (id === '3' ? 'Ravi' : '')), 'Disabled user|Ravi');
  assert.equal(say({ action: 'user.disable', targetType: 'user', targetId: '3', data: {} }), 'Disabled user|user 3');
  assert.equal(say({ action: 'role.assign', targetType: 'user', targetId: '3', data: { role: 'dev', project: 'web' } }, () => 'Ravi'), 'Gave Ravi the role|dev in web');
  assert.equal(say({ action: 'access.denied', targetType: 'route', targetId: 'DELETE /api/x', data: { reason: 'r' } }), 'Was refused:|DELETE /api/x');
  assert.equal(say({ action: 'thing.new_kind', targetType: 'thing', targetId: '4' }), 'thing.new_kind|thing 4');
  assert.equal(actorLabel(ev({ actor: null, action: 'auth.login_failed' })), 'Not signed in');
  assert.equal(actorLabel(ev({ actor: null })), 'Minzo server');
  assert.equal(actorLabel(ev({ actorName: 'Dev Tan' })), 'Dev Tan');
});

test('who names the actor with the username, and the username alone when there is no other name', () => {
  assert.equal(who(ev({ actorName: 'Dev Tan' })), 'Dev Tan (dev.tan)');
  assert.equal(who(ev({ actorName: '' })), 'dev.tan');
  assert.equal(who(ev()), 'dev.tan', 'a backup written without names');
  assert.equal(who(ev({ actor: null, actorName: '' })), 'system');
});

test('localInput writes a datetime-local value in the browser zone', () => {
  assert.equal(localInput(new Date(2026, 10, 2, 9, 5).getTime()), '2026-11-02T09:05');
});

test('CSV quotes what needs it, neutralises formulas and writes system for no actor', () => {
  const csv = auditCsv([ev({ actorName: 'Dev Tan', data: { note: 'a "b", c' } }), ev({ id: 8, actor: '=cmd|x', data: null }), ev({ id: 9, actor: null, targetId: '-1', data: { a: 1 } })]);
  const lines = csv.split('\r\n');
  assert.equal(lines[0], 'id,time,actor,action,targetType,targetId,data,actorName');
  assert.equal(lines[1], '7,2026-11-02T09:05:00Z,dev.tan,pipeline.update,pipeline,12,"{""note"":""a \\""b\\"", c""}",Dev Tan');
  assert.equal(lines[2], "8,2026-11-02T09:05:00Z,'=cmd|x,pipeline.update,pipeline,12,,");
  assert.equal(lines[3], "9,2026-11-02T09:05:00Z,system,pipeline.update,pipeline,'-1,\"{\"\"a\"\":1}\",");
  assert.equal(csv.endsWith('\r\n'), true);
});

test('matches needs every word somewhere in actor, action or target, ignoring case', () => {
  assert.equal(matches(ev(), 'DEV pipeline'), true);
  assert.equal(matches(ev(), 'dev role'), false);
  assert.equal(matches(ev({ actor: null }), 'system 12'), true);
  assert.equal(matches(ev(), '  '), true);
  assert.equal(matches(ev({ data: { address: '203.0.113.9' } }), '203.0.113'), true);
});
