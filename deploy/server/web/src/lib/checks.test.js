// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { FILE_KINDS, checkErrors, checkRow, freeKinds, fullRef, mergeBranches, move, newCheck, toBody } from './checks.js';

test('a 422 from POST checks lands on the check it names, by position from 0', () => {
  // api.js capitalises the server message and ends it with a full stop.
  const msg =
    'Check 0 (approval): name at least one approver in approverRoles or approverUsers\n' +
    'check 2 (branch_control): allowedBranches needs at least one entry, and no entry may be empty.';
  assert.deepEqual(checkErrors(msg), {
    byIndex: {
      0: 'name at least one approver in approverRoles or approverUsers',
      2: 'allowedBranches needs at least one entry, and no entry may be empty.',
    },
    rest: '',
  });
});

test('a 422 that names no check stays a general message', () => {
  assert.deepEqual(checkErrors('Missing permission environments.manage.'), {
    byIndex: {},
    rest: 'Missing permission environments.manage.',
  });
});

test('move swaps a check with its neighbour and leaves the list alone at an edge', () => {
  const list = ['a', 'b', 'c'];
  assert.deepEqual(move(list, 0, 1), ['b', 'a', 'c']);
  assert.deepEqual(move(list, 2, -1), ['a', 'c', 'b']);
  assert.equal(move(list, 0, -1), list);
  assert.equal(move(list, 2, 1), list);
  assert.deepEqual(list, ['a', 'b', 'c']);
});

test('toBody posts the ordered list with blank lines dropped and numbers as numbers', () => {
  const branch = newCheck('branch_control');
  branch.config.allowedBranches = ['main', ' ', 'release/* ', ''];
  const approval = newCheck('approval');
  approval.config = { ...approval.config, approverRoles: ['admin'], approverUsers: ['', 'lee.tan'], minApprovals: '2', timeoutMinutes: '60' };
  const template = { kind: 'required_template', config: { repository: 'platform/templates', connection: 'gh', paths: ['a.yml'], refs: [''] } };
  assert.deepEqual(toBody([approval, newCheck('exclusive_lock'), branch, template]), [
    { kind: 'approval', config: { approverRoles: ['admin'], approverUsers: ['lee.tan'], minApprovals: 2, allowRequester: false, timeoutMinutes: 60, instructions: '' } },
    { kind: 'exclusive_lock', config: {} },
    { kind: 'branch_control', config: { allowedBranches: ['main', 'release/*'] } },
    { kind: 'required_template', config: { repository: 'platform/templates', connection: 'gh', paths: ['a.yml'], refs: [] } },
  ]);
});

test('a new approval check starts with the server defaults', () => {
  assert.deepEqual(newCheck('approval').config, {
    approverRoles: [], approverUsers: [], minApprovals: 1, allowRequester: false, timeoutMinutes: 1440, instructions: '',
  });
  assert.notEqual(newCheck('branch_control').config, newCheck('branch_control').config);
});

test('an approval row reads Approval, its timeout, and four approver initials then +N', () => {
  const approval = { kind: 'approval', config: { approverUsers: ['lee', 'tan', 'wong', 'ng', 'ali'], approverRoles: [], timeoutMinutes: 1440 } };
  assert.deepEqual(checkRow(approval), {
    name: 'Approval',
    type: 'Approval',
    timeout: '1 day',
    approvers: ['lee', 'tan', 'wong', 'ng', 'ali'],
    initials: ['L', 'T', 'W', 'N'],
    more: 1,
    details: '',
  });
  const roles = { kind: 'approval', config: { approverUsers: ['lee.tan'], approverRoles: ['release_manager'], timeoutMinutes: 90 } };
  const named = checkRow(roles, (id) => ({ release_manager: 'Release Manager' })[id]);
  assert.deepEqual([named.approvers, named.initials, named.more, named.timeout], [['lee.tan', 'Release Manager'], ['LT', 'RM'], 0, '1 h 30 min']);
});

test('the other kinds read Check with a dash for timeout and their own details', () => {
  const row = (kind, config) => {
    const { name, type, timeout, details, initials } = checkRow({ kind, config });
    return [name, type, timeout, details, initials];
  };
  assert.deepEqual(row('branch_control', { allowedBranches: ['refs/heads/main', 'refs/heads/release/*', 'refs/tags/v1'] }), [
    'Branch control', 'Check', '-', 'main, release/*, refs/tags/v1', [],
  ]);
  assert.deepEqual(row('required_template', { repository: 'platform/templates', paths: ['deploy.yml', 'build.yml'], refs: [] }), [
    'Required template', 'Check', '-', 'platform/templates: deploy.yml, build.yml', [],
  ]);
  assert.deepEqual(row('exclusive_lock', {}), ['Exclusive lock', 'Check', '-', '', []]);
});

test('Add new offers only the kinds the environment does not have yet, in catalogue order', () => {
  const have = [{ kind: 'approval' }, { kind: 'branch_control' }];
  assert.deepEqual(freeKinds(have), ['required_template', 'exclusive_lock']);
  assert.deepEqual(freeKinds([]), ['branch_control', 'required_template', 'approval', 'exclusive_lock']);
  assert.deepEqual(freeKinds([{ kind: 'approval' }], FILE_KINDS), ['branch_control']);
  assert.deepEqual(freeKinds([...have, { kind: 'required_template' }, { kind: 'exclusive_lock' }]), []);
});

test('a picked branch joins the typed list as the full ref the server stores', () => {
  // A new branch_control check starts with one empty line, which the first pick fills.
  assert.deepEqual(mergeBranches(newCheck('branch_control').config.allowedBranches, ['main']), ['refs/heads/main']);
  assert.deepEqual(mergeBranches(['refs/heads/main'], ['release/1.2']), ['refs/heads/main', 'refs/heads/release/1.2']);
  assert.deepEqual(mergeBranches([], ['main', 'develop']), ['refs/heads/main', 'refs/heads/develop']);
  // The server stores refs/heads/<name>, so the picker inserts what the user would have typed.
  assert.equal(fullRef('main'), 'refs/heads/main');
  assert.equal(fullRef(' release/1.2 '), 'refs/heads/release/1.2');
  assert.equal(fullRef('refs/tags/v1'), 'refs/tags/v1');
});

test('a branch already in the list is not added a second time, however it was typed', () => {
  assert.deepEqual(mergeBranches(['main'], ['main']), ['main']);
  assert.deepEqual(mergeBranches([' main '], ['main']), [' main ']);
  assert.deepEqual(mergeBranches(['refs/heads/main'], ['main']), ['refs/heads/main']);
  assert.deepEqual(mergeBranches(['refs/heads/main'], ['main', 'main']), ['refs/heads/main']);
  assert.deepEqual(mergeBranches([''], ['main', 'main']), ['refs/heads/main']);
  // A ref is case-sensitive: Main and main are two branches.
  assert.deepEqual(mergeBranches(['refs/heads/Main'], ['main']), ['refs/heads/Main', 'refs/heads/main']);
});

test('merging keeps every typed line, globs included, and fills a blank line first', () => {
  // Only the server matches a glob, so release/1 is added beside the glob that may cover it.
  assert.deepEqual(mergeBranches(['refs/heads/release/*'], ['release/1']), ['refs/heads/release/*', 'refs/heads/release/1']);
  assert.deepEqual(mergeBranches(['main', '', 'refs/tags/v1'], ['develop']), ['main', 'refs/heads/develop', 'refs/tags/v1']);
  assert.deepEqual(mergeBranches(['main'], []), ['main']);
  assert.deepEqual(mergeBranches(['main'], ['']), ['main']);
});
