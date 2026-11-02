// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { activeFilters, filterQuery, filtersFromSearch, searchWithFilters } from './pipelines.js';

test('filtersFromSearch reads the run filters and ignores other parameters and blanks', () => {
  assert.deepEqual(filtersFromSearch('?tab=runs&state=failed&q=deploy&branch='), { q: 'deploy', state: 'failed' });
  assert.deepEqual(filtersFromSearch(''), {});
  assert.deepEqual(filtersFromSearch('?requestedFor=Ann%20Lee&repository=team%2Fapp'), { repository: 'team/app', requestedFor: 'Ann Lee' });
});

test('searchWithFilters keeps other parameters, sets the filters that are set and drops the others', () => {
  assert.equal(searchWithFilters('?tab=runs', { state: 'failed', q: ' deploy ' }), '?tab=runs&q=deploy&state=failed');
  assert.equal(searchWithFilters('?tab=runs&state=failed&q=x', {}), '?tab=runs');
  assert.equal(searchWithFilters('?state=failed', { state: '' }), '');
  assert.equal(searchWithFilters('', { requestedFor: 'Ann Lee' }), '?requestedFor=Ann+Lee');
});

test('the address round-trips every filter into the same API query', () => {
  const filters = { q: '20261022.1', state: 'waiting', repository: 'team/app', requestedFor: 'Ann Lee', branch: 'feature/cart' };
  const back = filtersFromSearch(searchWithFilters('?tab=runs', filters));
  assert.deepEqual(back, filters);
  assert.equal(filterQuery(back), filterQuery(filters));
  assert.equal(activeFilters(back), 5);
});
