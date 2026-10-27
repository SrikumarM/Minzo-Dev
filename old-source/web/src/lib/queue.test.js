// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { fieldFor, initialValues, queueBody } from './queue.js';

const p = (name, type, over = {}) => ({ name, displayName: name, type, default: null, values: [], required: true, ...over });

test('fieldFor picks one field per parameter type (docs/web-ui.md section 5)', () => {
  assert.equal(fieldFor(p('a', 'number', { values: ['1', '2'] })), 'select');
  assert.equal(fieldFor(p('a', 'string')), 'text');
  assert.equal(fieldFor(p('a', 'number')), 'number');
  assert.equal(fieldFor(p('a', 'boolean')), 'checkbox');
  assert.equal(fieldFor(p('a', 'stringList')), 'list');
  for (const t of ['object', 'step', 'stepList', 'job', 'jobList', 'deployment', 'deploymentList', 'stage', 'stageList']) assert.equal(fieldFor(p('a', t)), 'yaml', t);
});

test('initialValues fill from the source run, else the default; a required parameter starts empty', () => {
  const params = [
    p('target', 'string'),
    p('workers', 'number', { default: '1', values: ['1', '2'], required: false }),
    p('dryRun', 'boolean', { default: 'true', required: false }),
    p('hosts', 'stringList', { default: ['a', 'b'], required: false }),
    p('extra', 'object', { default: { a: 1 }, required: false }),
  ];
  assert.deepEqual(initialValues(params, {}), { target: '', workers: '1', dryRun: true, hosts: ['a', 'b'], extra: '{\n  "a": 1\n}' });
  assert.deepEqual(initialValues(params, { target: 'web-01', dryRun: 'false', hosts: ['c'], gone: 'x' }), {
    target: 'web-01',
    workers: '1',
    dryRun: false,
    hosts: ['c'],
    extra: '{\n  "a": 1\n}',
  });
});

test('queueBody sends only declared parameters, leaves empty ones to the server, and keeps named variables', () => {
  const params = [p('target', 'string'), p('dryRun', 'boolean', { required: false }), p('hosts', 'stringList', { required: false }), p('extra', 'object', { required: false })];
  const body = queueBody('main', params, { target: '', dryRun: false, hosts: ['a', ''], extra: 'a: 1', gone: 'x' }, [
    { name: 'verbose', value: 'true' },
    { name: '', value: 'dropped' },
  ]);
  assert.deepEqual(body, { branch: 'main', parameters: { dryRun: 'false', hosts: ['a'], extra: 'a: 1' }, variables: { verbose: 'true' } });
});
