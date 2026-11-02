// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { sidebar } from './nav.js';
import { match, redirect, switchPath } from './router.js';

const CATALOGUE = [
  ['pipelines.view', 'Pipelines', 'project'],
  ['templates.view', 'Templates', 'global'],
  ['pools.view', 'Pools and agents', 'global'],
].map(([id, screen, judged]) => ({ id, screen, judged }));

const items = (effective, project) =>
  sidebar(CATALOGUE, effective, project).groups.flatMap((g) => g.items.map((i) => `${g.label}: ${i.label} ${i.href}`));

test('Templates is a global screen beside Pools and agents, judged on the global role (ADR 0031)', () => {
  const global = { 'pipelines.view': 'all', 'templates.view': 'own', 'pools.view': 'all' };
  assert.deepEqual(items({ global, projects: {} }, 'web'), ['Delivery: Pipelines /p/web/pipelines', 'Agents: Templates /templates', 'Agents: Pools and agents /pools']);
  // It needs no current project, and a project role that grants templates.view does not show it.
  assert.deepEqual(items({ global, projects: {} }, undefined), ['Agents: Templates /templates', 'Agents: Pools and agents /pools']);
  assert.deepEqual(items({ global: {}, projects: { web: { 'pipelines.view': 'all', 'templates.view': 'all' } } }, 'web'), ['Delivery: Pipelines /p/web/pipelines']);
});

test('the template routes have no project, and the old project ones redirect to them', () => {
  assert.deepEqual(match('/templates'), { name: 'templates', params: {} });
  assert.deepEqual(match('/templates/12'), { name: 'template', params: { id: 12 } });
  assert.equal(match('/p/web/templates').name, 'notfound');
  assert.equal(redirect('/p/web/templates', ['web'], null), '/templates');
  assert.equal(redirect('/p/Mixed-Case/templates/12', ['Mixed-Case'], null), '/templates/12');
  assert.equal(redirect('/p/web/templates/x', ['web'], null), null);
  assert.equal(redirect('/p/web/pipelines', ['web'], null), null);
  // Choosing a project on a global screen opens that project's Dashboard.
  assert.equal(switchPath('/templates/12', 'api'), '/p/api');
});
