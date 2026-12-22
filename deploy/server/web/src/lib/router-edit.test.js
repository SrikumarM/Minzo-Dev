// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { match, switchPath } from './router.js';

test('the YAML editor route matches, and a project switch from it opens the pipelines list', () => {
  assert.deepEqual(match('/p/web/pipelines/7/edit'), { name: 'pipeline-edit', params: { project: 'web', id: 7 } });
  assert.equal(switchPath('/p/web/pipelines/7/edit', 'api'), '/p/api/pipelines');
  assert.equal(switchPath('/p/web/pipelines/7', 'api'), '/p/api/pipelines');
  assert.equal(switchPath('/p/web/library/files/7', 'api'), '/p/api/library');
});
