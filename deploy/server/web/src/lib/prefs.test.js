// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { CHOICES, DEFAULTS, attrs, normalize, settings, use } from './prefs.js';
import { absolute, clockOpts, relative, stamp, zone } from './time.js';
import { clock } from './logs.js';
import { landing } from './router.js';

const reset = () => use({});

test('normalize keeps good values and defaults a missing, mistyped or unknown one', () => {
  assert.deepEqual(normalize(null), DEFAULTS);
  const got = normalize({ theme: 'dark', pageSize: 100, logWrap: false, motion: 'sometimes', timeZone: 5, extra: 1 });
  assert.equal(got.theme, 'dark');
  assert.equal(got.pageSize, 100);
  assert.equal(got.logWrap, false);
  assert.equal(got.motion, 'system'); // not a choice
  assert.equal(got.timeZone, ''); // not a string
  assert.equal('extra' in got, false);
  assert.equal(normalize({ pageSize: 7 }).pageSize, 10);
  for (const [k, list] of Object.entries(CHOICES)) assert.ok(list.includes(DEFAULTS[k]), `${k} default is a choice`);
});

test('textSize is a concrete scale: the server resolves the org sentinel away', () => {
  assert.equal(normalize({}).textSize, 'default');
  assert.equal(normalize({ textSize: 'compact' }).textSize, 'compact');
  assert.equal(normalize({ textSize: 'small' }).textSize, 'small');
  assert.equal(normalize({ textSize: 'xsmall' }).textSize, 'xsmall');
  assert.equal(normalize({ textSize: 'org' }).textSize, 'default'); // 'org' is not an effective value here
  assert.equal(normalize({ textSize: 'huge' }).textSize, 'default');
});

test('the root attributes leave system choices to the operating system', () => {
  assert.deepEqual(attrs(normalize({})), { 'data-theme': null, 'data-motion': null });
  assert.deepEqual(attrs(normalize({ theme: 'light', motion: 'full' })), { 'data-theme': 'light', 'data-motion': 'full' });
});

test('time follows the chosen zone, clock and date style', () => {
  const iso = '2026-10-23T14:05:09Z';
  reset();
  assert.equal(absolute(iso, 'UTC'), '23 Oct 2026, 14:05:09 UTC');
  use({ timeZone: 'Asia/Jakarta', timeFormat: '12h', dateFormat: 'iso' });
  assert.match(absolute(iso), /^2026-10-23 9:05:09 pm GMT\+7$/);
  assert.match(stamp(iso), /^2026-10-23 9:05:09 pm$/);
  use({ timeZone: 'UTC', dateFormat: 'mdy', timeFormat: '24h' });
  assert.match(stamp(iso), /^10\/23\/2026, 14:05:09$/);
  use({ dateFormat: 'dmy', timeZone: 'UTC' });
  assert.equal(relative('2026-10-01T00:00:00Z', Date.parse(iso)), '01/10/2026');
  reset();
});

test('a zone name the browser does not know is the browser zone, not a crash', () => {
  use({ timeZone: 'Mars/Olympus' });
  assert.equal(zone(), undefined);
  assert.match(clock('2026-10-20T08:41:02.120Z'), /^\d\d:\d\d:\d\d\.120$/);
  assert.doesNotThrow(() => absolute('2026-10-20T08:41:02Z'));
  reset();
});

test('the log clock follows the zone and the 12-hour choice', () => {
  use({ timeZone: 'Asia/Jakarta' });
  assert.equal(clock('2026-10-20T08:41:02.120Z'), '15:41:02.120');
  use({ timeZone: 'Asia/Jakarta', timeFormat: '12h' });
  assert.match(clock('2026-10-20T08:41:02.120Z'), /^0?3:41:02\.120 pm$/);
  assert.deepEqual(clockOpts('12h'), { hour12: true });
  reset();
});

test('use updates the live settings and returns a copy', () => {
  const got = use({ pageSize: 100, logFontSize: 'large' });
  assert.equal(settings.pageSize, 100);
  assert.equal(got.logFontSize, 'large');
  got.pageSize = 1;
  assert.equal(settings.pageSize, 100);
  reset();
});

test('landing follows the default project and landing page, and next still wins', () => {
  const p = ['web', 'api'];
  assert.equal(landing(null, p, 'web'), '/p/web');
  assert.equal(landing(null, p, 'web', { defaultProject: 'api' }), '/p/api');
  assert.equal(landing(null, p, 'web', { defaultProject: 'API', landingPage: 'pipelines' }), '/p/api/pipelines');
  assert.equal(landing(null, p, 'web', { defaultProject: 'gone', landingPage: 'pipelines' }), '/p/web/pipelines');
  assert.equal(landing(null, p, 'web', { landingPage: 'overview' }), '/overview');
  assert.equal(landing('/runs/12', p, 'web', { defaultProject: 'api', landingPage: 'pipelines' }), '/runs/12');
  assert.equal(landing(null, [], null, { landingPage: 'pipelines' }), '/');
});
