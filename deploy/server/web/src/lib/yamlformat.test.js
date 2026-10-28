// SPDX-License-Identifier: Apache-2.0
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { format, problems } from './yamlformat.js';

test('format re-indents and keeps comments, order and expressions', () => {
  const src = [
    '# build',
    'parameters:',
    '    - name: env',
    '      default: dev',
    'steps:',
    '- ${{ if eq(parameters.env, \'prod\') }}:',
    '    - script: echo prod   # only prod',
    '- script: echo $(Build.BuildId)',
    '  displayName: "Say ${{ parameters.env }}"',
    '',
  ].join('\n');
  assert.equal(
    format(src),
    [
      '# build',
      'parameters:',
      '  - name: env',
      '    default: dev',
      'steps:',
      "  - ${{ if eq(parameters.env, 'prod') }}:",
      '      - script: echo prod # only prod',
      '  - script: echo $(Build.BuildId)',
      '    displayName: "Say ${{ parameters.env }}"',
      '',
    ].join('\n'),
  );
});

test('format refuses text the parser rejects, and leaves an empty text alone', () => {
  assert.throws(() => format('steps: [\n'), /Missing|flow|end/i);
  assert.equal(format(''), '');
});

test('problems gives offsets of parse errors, and none for valid YAML', () => {
  assert.deepEqual(problems('pool: linux\nsteps:\n  - script: make\n'), []);
  const [p] = problems('a: 1\n b: 2\n');
  assert.equal(p.severity, 'error');
  assert.ok(p.from >= 0 && p.to >= p.from);
});
