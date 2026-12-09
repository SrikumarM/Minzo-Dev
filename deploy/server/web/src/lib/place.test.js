// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { cssRect, cssViewport, place } from './place.js';

const vp = { width: 1280, height: 800 };
const anchor = (top, left = 100, width = 300, height = 36) => ({ top, bottom: top + height, left, right: left + width, width });
const panel = (height, width = 200) => ({ width, height });

test('a panel opens below its anchor when it fits', () => {
  const r = place({ anchor: anchor(100), panel: panel(200), viewport: vp });
  assert.equal(r.side, 'below');
  assert.equal(r.top, 140); // anchor bottom 136 + gap 4
  assert.equal(r.left, 100);
  assert.equal(r.maxHeight, 800 - 136 - 4 - 8);
});

test('it opens above when below does not fit and above has more room', () => {
  const r = place({ anchor: anchor(600), panel: panel(300), viewport: vp });
  assert.equal(r.side, 'above');
  assert.equal(r.top, 600 - 4 - 300);
});

test('it keeps below, with a clamped maxHeight, when neither side fits and below has more room', () => {
  const r = place({ anchor: anchor(60), panel: panel(900), viewport: vp });
  assert.equal(r.side, 'below');
  assert.equal(r.maxHeight, 800 - 96 - 4 - 8);
  assert.equal(r.top, 100);
});

test('when neither side fits and above has more room it opens above, clamped', () => {
  const r = place({ anchor: anchor(500), panel: panel(900), viewport: vp });
  assert.equal(r.side, 'above');
  assert.equal(r.maxHeight, 500 - 4 - 8);
  assert.equal(r.top, 8);
});

test('the limit caps maxHeight', () => {
  assert.equal(place({ anchor: anchor(100), panel: panel(900), viewport: vp, limit: 256 }).maxHeight, 256);
});

test('left is clamped at both edges, and end alignment ends at the anchor right edge', () => {
  assert.equal(place({ anchor: anchor(100, -50), panel: panel(100), viewport: vp }).left, 8);
  assert.equal(place({ anchor: anchor(100, 1200, 60), panel: panel(100, 200), viewport: vp }).left, 1280 - 200 - 8);
  assert.equal(place({ anchor: anchor(100, 500, 100), panel: panel(100, 180), viewport: vp, align: 'end' }).left, 600 - 180);
});

test('matchWidth uses the anchor width, never wider than the viewport allows', () => {
  assert.equal(place({ anchor: anchor(100, 100, 300), panel: panel(100, 50), viewport: vp, matchWidth: true }).width, 300);
  const phone = { width: 360, height: 740 };
  const r = place({ anchor: anchor(100, 8, 500), panel: panel(100), viewport: phone, matchWidth: true });
  assert.equal(r.width, 344);
  assert.equal(r.left, 8);
});

test('an anchor partly off screen still gives a rect inside the margins', () => {
  const r = place({ anchor: anchor(-60), panel: panel(120), viewport: vp });
  assert.ok(r.top >= 8 && r.top + 120 <= 800 - 8);
  const low = place({ anchor: anchor(790), panel: panel(120), viewport: vp });
  assert.ok(low.top >= 8 && low.top + 120 <= 800 - 8);
});

test('cssRect turns the screen px of a zoomed page back into CSS px', () => {
  const el = (currentCSSZoom) => ({ currentCSSZoom, getBoundingClientRect: () => ({ top: 75, bottom: 150, left: 30, right: 105, width: 75, height: 75 }) });
  assert.deepEqual(cssRect(el(0.75)), { top: 100, bottom: 200, left: 40, right: 140, width: 100, height: 100 });
  assert.equal(cssRect(el(undefined)).top, 75); // no zoom support: unchanged
});

test('cssViewport is the window in CSS px under zoom, from screen-px measures', () => {
  const doc = { documentElement: { getBoundingClientRect: () => ({ width: 1650 }) } };
  const v = cssViewport({ currentCSSZoom: 0.5 }, doc, 550);
  assert.deepEqual(v, { width: 3300, height: 1100 });
});
