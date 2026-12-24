// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { match, safeNext, landing, redirect, canonicalProject, switchPath } from './router.js';

test('match finds every route of docs/web-ui.md section 1 and the extra routes', () => {
  const cases = [
    ['/p/web', 'dashboard', { project: 'web' }],
    ['/p/web/pipelines', 'pipelines', { project: 'web' }],
    ['/approvals', 'approvals', {}],
    ['/p/web/environments', 'environments', { project: 'web' }],
    ['/agents', 'agents', {}],
    ['/pools', 'pools', {}],
    ['/agents/tokens', 'regtokens', {}],
    ['/p/web/connections', 'connections', { project: 'web' }],
    ['/p/web/library', 'library', { project: 'web' }],
    ['/p/web/library/files/4', 'secure-file', { project: 'web', id: 4 }],
    ['/user-management/users', 'users', {}],
    ['/organization/audit', 'audit', {}],
    ['/user-management/roles', 'roles', {}],
    ['/organization/projects', 'projects', {}],
    ['/approval-requests', 'approval-requests', {}],
    ['/approval-requests/settings', 'approval-settings', {}],
    ['/agents/tasks', 'tasks', {}],
    ['/guide', 'guide', {}],
    ['/guide/yaml-reference', 'guidePage', { page: 'yaml-reference' }],
    ['/connections/kinds', 'connection-kinds', {}],
    ['/guide/CmdLine%402', 'guidePage', { page: 'CmdLine@2' }],
    ['/runs/12', 'run', { id: 12 }],
    ['/p/web/pipelines/new', 'pipelines-new', { project: 'web' }],
    ['/p/web/pipelines/3', 'pipeline', { project: 'web', id: 3 }],
    ['/p/web/environments/4', 'environment', { project: 'web', id: 4 }],
    ['/login', 'login', {}],
    ['/signup', 'signup', {}],
    ['/', 'home', {}],
  ];
  for (const [path, name, params] of cases) assert.deepEqual(match(path), { name, params }, path);
});

test('match sends an unknown path to Not found', () => {
  for (const path of ['/nope', '/guide/', '/guide/a/b', '/runs/x', '/p/web/pipelines/3/x', '/agents/', '/tasks', '/account', '/p/%E0%A4%A/pipelines']) {
    assert.equal(match(path).name, 'notfound', path);
  }
});

test('safeNext accepts a known path and refuses other sites, scripts, /login and /signup', () => {
  assert.equal(safeNext('/runs/12'), '/runs/12');
  assert.equal(safeNext('/p/web/pipelines?branch=main'), '/p/web/pipelines?branch=main');
  for (const next of ['//x', 'https://x', '/\\x', 'javascript:alert(1)', '/login', '/login?next=/runs/1', '/signup', '/nope', null]) {
    assert.equal(safeNext(next), null, String(next));
  }
});

test('landing goes to next, else the last project when still listed, else the first, else home', () => {
  assert.equal(landing('/runs/12', ['web'], 'web'), '/runs/12');
  assert.equal(landing('//x', ['web', 'api'], 'api'), '/p/api');
  assert.equal(landing(null, ['web', 'api'], 'gone'), '/p/web');
  assert.equal(landing(null, [], 'gone'), '/');
  assert.equal(landing(null, ['Mixed-Case', 'web'], 'MIXED-CASE'), '/p/Mixed-Case', 'a remembered project in another case still lands');
  assert.equal(landing(null, ['null', 'web'], null), '/p/null', 'nothing remembered: the first project, not one named like the empty value');
});

test('canonicalProject spells the project as stored and leaves other paths alone', () => {
  const projects = ['Mixed-Case', 'web'];
  assert.equal(canonicalProject('/p/MIXED-CASE', projects), '/p/Mixed-Case');
  assert.equal(canonicalProject('/p/mixed-case/pipelines/3', projects), '/p/Mixed-Case/pipelines/3');
  assert.equal(canonicalProject('/p/web/pipelines', projects), '/p/web/pipelines', 'the stored spelling: no change');
  assert.equal(canonicalProject('/p/WEB', ['web']), '/p/web');
  assert.equal(canonicalProject('/p/unknown/pipelines', projects), '/p/unknown/pipelines', 'unknown project: unchanged');
  assert.equal(canonicalProject('/agents', projects), '/agents');
  assert.equal(canonicalProject('/runs/12', projects), '/runs/12');
});

test('AE23: /approvals redirects to the Dashboard of the last project, other paths stay', () => {
  assert.equal(redirect('/approvals', ['web', 'api'], 'api'), '/p/api?tab=reviews', 'on the tab it came for');
  assert.equal(redirect('/approvals', ['web', 'api'], 'gone'), '/p/web?tab=reviews');
  assert.equal(redirect('/approvals', [], null), '/', 'with no project there is no tab to open');
  assert.equal(redirect('/tasks', ['web'], 'web'), '/agents/tasks', 'the old Tasks address opens the imported tasks');
  assert.equal(redirect('/account', ['web'], 'web'), '/', 'My account became a popup; its old page opens home');
  assert.equal(redirect('/admin/users/sso', ['web'], 'web'), '/organization/sign-in', 'the old SSO tab opens the Sign-in tab under Organization preferences');
  assert.equal(redirect('/admin/users/mfa', ['web'], 'web'), '/organization/sign-in/two-step', 'the old MFA tab opens the Two-step tab');
  // The global admin screens left the single /admin/* namespace for the menu they sit in (rebrand R1); the old paths redirect.
  assert.equal(redirect('/admin/regtokens', ['web'], 'web'), '/agents/tokens', 'Tokens moved under Agents');
  assert.equal(redirect('/admin/users', ['web'], 'web'), '/user-management/users', 'Users moved under User management');
  assert.equal(redirect('/admin/backups/jobs', ['web'], 'web'), '/backups/database/jobs', 'a sub-path moves with its screen');
  assert.equal(redirect('/admin/sign-in', ['web'], 'web'), '/organization/sign-in', 'the old Sign-in path redirects into Organization');
  assert.equal(redirect('/organization/approval-requests', ['web'], 'web'), '/approval-requests', 'Approval requests left Organization');
  assert.equal(redirect('/organization/sign-in', ['web'], 'web'), null, 'Sign-in is a screen, not a redirect');
  assert.equal(match('/organization/sign-in/two-step').name, 'sign-in-two-step');
  assert.equal(match('/organization/sign-in/policy').name, 'sign-in-policy');
  for (const path of ['/p/web', '/agents', '/nope']) assert.equal(redirect(path, ['web'], 'web'), null, path);
  // A bookmark still survives sign-in, and then redirects.
  assert.equal(safeNext('/approvals'), '/approvals');
});

test('switchPath keeps the screen in another project, drops an object id, and sends a run to the Dashboard', () => {
  const cases = [
    ['/p/A/pipelines', 'B', '/p/B/pipelines'],
    ['/p/A', 'B', '/p/B'],
    ['/p/A/pipelines/new', 'B', '/p/B/pipelines/new'],
    ['/p/A/pipelines/5', 'B', '/p/B/pipelines'],
    ['/p/A/environments/3', 'B', '/p/B/environments'],
    ['/p/A/library', 'my proj', '/p/my%20proj/library'],
    ['/runs/12', 'B', '/p/B'],
    ['/user-management/users', 'B', '/p/B'],
  ];
  for (const [path, to, want] of cases) assert.equal(switchPath(path, to), want, path);
});
