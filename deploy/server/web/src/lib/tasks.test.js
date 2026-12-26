// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { afterOne, deletePath, ref } from './tasks.js';

const t = { id: '7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11', name: 'WebhookNotify', version: '1.2.0', versions: ['1.2.0', '1.0.0'] };

test('ref is the name and major a pipeline writes', () => {
  assert.equal(ref(t), 'WebhookNotify@1');
});

test('afterOne names the version that runs instead, or says the major is gone', () => {
  assert.equal(afterOne(t), 'WebhookNotify@1 then runs version 1.0.0.');
  assert.match(afterOne({ ...t, versions: ['1.2.0'] }), /^WebhookNotify@1 is then gone/);
  assert.match(afterOne({ ...t, versions: undefined }), /is then gone/);
});

test('deletePath deletes one version or the whole task', () => {
  assert.equal(deletePath(t, false), '/api/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11/versions/1.2.0');
  assert.equal(deletePath(t, true), '/api/tasks/7f3c2a64-8c0e-4b8a-9d38-5b8f0d1c2e11');
});
