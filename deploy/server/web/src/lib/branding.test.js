// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { appNameProblem } from './branding.js';

test('an application name has at most 20 characters and no two spaces or symbols in a row', () => {
  for (const ok of ['', 'BatikAir CI/CD', 'Twenty chars exactly', 'Über Ops 2']) assert.equal(appNameProblem(ok), '', ok);
  assert.match(appNameProblem('Twenty-one characters'), /at most 20 .* this is 21/);
  for (const bad of ['Acme  CI', 'Acme--CI', 'Acme - CI']) assert.match(appNameProblem(bad), /one space or symbol/, bad);
});
