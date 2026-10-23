// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { checkErrors, move, newCheck, toBody } from './checks.js';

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
