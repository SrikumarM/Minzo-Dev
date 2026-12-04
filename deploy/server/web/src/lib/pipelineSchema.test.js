// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { contextAt, completionsAt } from './pipelineSchema.js';

// at returns the context kind/context at the caret marked by '|' in the text.
function at(text) {
  const pos = text.indexOf('|');
  return contextAt(text.replace('|', ''), pos);
}

test('root keys at the top level', () => {
  assert.deepEqual(at('|'), { kind: 'keys', context: 'root', word: '' });
  assert.deepEqual(at('na|'), { kind: 'keys', context: 'root', word: 'na' });
});

test('steps-only root is still root', () => {
  assert.equal(at('steps:\n  - script: echo\nna|').context, 'root');
});

test('stage keys inside a stage item', () => {
  const t = 'stages:\n  - stage: Build\n    dis|';
  assert.deepEqual(at(t), { kind: 'keys', context: 'stage', word: 'dis' });
});

test('job keys inside a job item', () => {
  const t = 'stages:\n  - stage: Build\n    jobs:\n      - job: compile\n        po|';
  assert.equal(at(t).context, 'job');
});

test('deployment keys inside a deployment item', () => {
  const t = 'jobs:\n  - deployment: web\n    env|';
  assert.equal(at(t).context, 'deployment');
});

test('runOnce keys inside a strategy runOnce block', () => {
  const t = 'jobs:\n  - deployment: web\n    strategy:\n      runOnce:\n        de|';
  assert.equal(at(t).context, 'runOnce');
});

test('step kinds offered on a fresh dash in a steps list', () => {
  const t = 'steps:\n  - |';
  assert.equal(at(t).kind, 'stepKind');
});

test('script step keys after its kind', () => {
  const t = 'steps:\n  - script: echo hi\n    workingD|';
  assert.deepEqual(at(t), { kind: 'keys', context: 'script', word: 'workingD' });
});

test('task name offered as the value of task:', () => {
  assert.deepEqual(at('steps:\n  - task: |'), { kind: 'taskName', word: '' });
  assert.deepEqual(at('steps:\n  - task: Py|'), { kind: 'taskName', word: 'Py' });
});

test('input names offered inside a task inputs block', () => {
  const t = 'steps:\n  - task: PythonRun@1\n    inputs:\n      scr|';
  assert.deepEqual(at(t), { kind: 'inputName', task: 'PythonRun', word: 'scr' });
});

test('an unrecognised nesting offers nothing, never wrong keys', () => {
  assert.equal(at('trigger:\n  branches:\n    include:\n      - |').kind, 'none');
});

test('completionsAt drops a rejected key and filters by the typed word', () => {
  const schema = {
    keys: { pool: ['name', 'demands', 'vmImage'] },
    rejected: { 'pool.vmImage': 'no hosted agents' },
    stepKinds: ['script', 'task'],
  };
  const text = 'pool:\n  |';
  const { from, options } = completionsAt(text, text.indexOf('|'), schema, []);
  assert.equal(from, text.indexOf('|'));
  assert.deepEqual(
    options.map((o) => o.label),
    ['name', 'demands'],
  );
});

test('completionsAt offers a task’s inputs by name', () => {
  const tasks = [{ name: 'PythonRun', inputs: [{ name: 'script' }, { name: 'pythonInterpreter' }] }];
  const text = 'steps:\n  - task: PythonRun@1\n    inputs:\n      ';
  const { options } = completionsAt(text, text.length, {}, tasks);
  assert.deepEqual(
    options.map((o) => o.label),
    ['script', 'pythonInterpreter'],
  );
});

test('completionsAt offers task names with their major version only', () => {
  const tasks = [{ name: 'InstallNode', versions: ['1'] }, { name: 'PythonRun', versions: ['2'] }, { name: 'InstallDocker', versions: ['1.0.0'] }];
  const text = 'steps:\n  - task: ';
  const { options } = completionsAt(text, text.length, {}, tasks);
  assert.deepEqual(
    options.map((o) => o.label),
    ['InstallNode@1', 'PythonRun@2', 'InstallDocker@1'],
  );
});

test('completionsAt returns null where nothing applies', () => {
  const text = 'trigger:\n  branches:\n    include:\n      - |';
  assert.equal(completionsAt(text, text.length, {}, []), null);
});
