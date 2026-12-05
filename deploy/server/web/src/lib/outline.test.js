// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { outline } from './outline.js';

// A label-and-line shape of the tree, so a test reads at a glance.
const shape = (nodes) => nodes.map((n) => ({ kind: n.kind, label: n.label, line: n.line, children: shape(n.children) }));

test('stages, jobs and steps nest, displayName wins the label', () => {
  const yaml = `stages:
  - stage: build
    displayName: Build it
    jobs:
      - job: compile
        steps:
          - script: make
            displayName: Compile
          - task: Docker@1
`;
  assert.deepEqual(shape(outline(yaml)), [
    {
      kind: 'stage',
      label: 'Build it',
      line: 2,
      children: [
        {
          kind: 'job',
          label: 'compile',
          line: 5,
          children: [
            { kind: 'step', label: 'Compile', line: 7, children: [] },
            { kind: 'step', label: 'Docker@1', line: 9, children: [] },
          ],
        },
      ],
    },
  ]);
});

test('a pipeline of root jobs has no stage', () => {
  const yaml = `jobs:
  - job: test
    steps:
      - bash: go test ./...
`;
  assert.deepEqual(shape(outline(yaml)), [
    { kind: 'job', label: 'test', line: 2, children: [{ kind: 'step', label: 'go test ./...', line: 4, children: [] }] },
  ]);
});

test('a pipeline of root steps has no job', () => {
  const yaml = `steps:
  - script: echo hi
  - checkout: self
`;
  assert.deepEqual(shape(outline(yaml)), [
    { kind: 'step', label: 'echo hi', line: 2, children: [] },
    { kind: 'step', label: 'self', line: 3, children: [] },
  ]);
});

test('deployment steps under strategy.runOnce.deploy parent to the deployment', () => {
  const yaml = `jobs:
  - deployment: web
    environment: prod
    strategy:
      runOnce:
        deploy:
          steps:
            - script: ./deploy.sh
            - template: steps/notify.yml
`;
  assert.deepEqual(shape(outline(yaml)), [
    {
      kind: 'job',
      label: 'web',
      line: 2,
      children: [
        { kind: 'step', label: './deploy.sh', line: 8, children: [] },
        { kind: 'step', label: 'steps/notify.yml', line: 9, children: [] },
      ],
    },
  ]);
});
