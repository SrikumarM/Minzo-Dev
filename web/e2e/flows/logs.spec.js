// SPDX-License-Identifier: Apache-2.0
//
// F3 / AE4: a run queued from the pipeline page streams its log live, Follow lets go when the
// reader scrolls up, and a reload mid-stream shows no line twice. AE8: a log line holding markup
// shows as text, with no dialog and no console error (the fixture fails on either).
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('slow-log streams live, lets go on scroll, survives a reload and shows markup as text', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines['slow-log']}`);
  await page.getByRole('button', { name: 'Run pipeline' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run slow-log' });
  await expect(dialog.getByText('This branch declares no parameters.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Queue run' }).click();
  await expect(page).toHaveURL(/\/runs\/\d+$/);
  const jobsTab = page.getByRole('button', { name: 'Jobs', exact: true });
  await jobsTab.click();

  const log = page.getByRole('region', { name: 'Log lines' });
  const follow = page.getByRole('button', { name: 'Follow' });
  const line = (n) => log.getByText(`slow line ${n}`, { exact: true });
  await expect(line(3)).toBeVisible({ timeout: 30_000 });
  await expect(follow).toHaveAttribute('aria-pressed', 'true');
  const markup = log.getByText('<img src=x onerror=alert(1)>', { exact: true });
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
  await expect(line(8)).toBeVisible();

  // The frame holds about 22 lines; once it scrolls, scrolling up lets go of the newest line.
  await expect(line(35)).toBeAttached({ timeout: 30_000 });
  await log.evaluate((el) => el.scrollTo(0, 0));
  await expect(follow).toHaveAttribute('aria-pressed', 'false');
  await expect(line(40)).toBeAttached();
  expect(await log.evaluate((el) => el.scrollTop)).toBe(0);

  await page.reload();
  await jobsTab.click();
  await expect(line(45)).toBeAttached();
  await expect(page.getByRole('button', { name: 'Follow' })).toBeVisible();
  const ids = () => log.locator('[data-line]').evaluateAll((els) => els.map((e) => e.dataset.line));
  let seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await shot(page, 'run-live');

  await expect(line(60)).toBeAttached({ timeout: 30_000 });
  await expect(page.getByRole('button', { name: 'Follow' })).toBeHidden({ timeout: 15_000 });
  seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await expect(log.getByText(/^slow line \d+$/)).toHaveCount(60);
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
});

// R26, AE3 (KTD13): the log of a running dispatch, with every log request answered by mock. The
// params run's timeline is rewritten so its first dispatch runs, which makes the viewer stream.
// answer(url, n) gives the route.fulfill options for the n-th stream request, or for the ?limit=1
// probe with n 0.
async function liveLog(page, answer) {
  const id = seed().runs.params.id;
  await page.route(`**/api/runs/${id}/timeline`, async (route) => {
    const timeline = await (await route.fetch()).json();
    const d = timeline.stages[0].jobs[0].dispatches[0];
    Object.assign(d, { status: 'running', result: '' });
    await route.fulfill({ json: timeline });
  });
  const calls = [];
  let streams = 0;
  await page.route('**/api/dispatches/*/logs?*', async (route) => {
    const url = new URL(route.request().url());
    calls.push({ url, at: Date.now() });
    await route.fulfill(answer(url, url.searchParams.has('stream') ? ++streams : 0));
  });
  await page.goto(`/runs/${id}`);
  await page.getByRole('button', { name: 'Jobs', exact: true }).click();
  return calls;
}

const failure = (status, code) => ({ status, json: { error: { code, message: `injected ${code}` } } });
const event = (n) => `event: log\nid: 1:${n}\ndata: ${JSON.stringify({ stepSeq: 1, lineNo: n, ts: '2026-10-23T08:00:00Z', text: `mock line ${n}` })}\n\n`;
const stream = (...events) => ({ status: 200, contentType: 'text/event-stream', body: events.join('') });

async function expectStopped(page, calls) {
  const panel = page.getByRole('region', { name: 'Log', exact: true });
  await expect(panel.getByRole('status')).toHaveText('This log is not available');
  await expect(page.getByRole('button', { name: 'Follow' })).toBeHidden();
  const seen = calls.length;
  await page.waitForTimeout(6000);
  expect(calls.length).toBe(seen);
  return panel;
}

for (const [name, lost] of [
  ['404', failure(404, 'not_found')],
  ['403 other than password_change_required', failure(403, 'forbidden')],
]) {
  test.describe(`a lost log answering ${name}`, () => {
    test.use({ allowCalls: [`${lost.status} /api/dispatches/`] });

    test('shows that the log is not available and stops asking', async ({ page }) => {
      const calls = await liveLog(page, () => lost);
      const panel = await expectStopped(page, calls);
      expect(calls.some((c) => c.url.searchParams.get('limit') === '1')).toBe(true);
      for (const text of ['Waiting for output', 'This step produced no output', 'This step did not run', 'Reconnecting']) {
        await expect(panel.getByText(text)).toHaveCount(0);
      }
    });
  });
}

test.describe('a log lost after lines arrived', () => {
  test.use({ allowCalls: ['404 /api/dispatches/'] });

  test('keeps the lines under the notice', async ({ page }) => {
    // The first stream sends two lines and ends; the browser's own reconnect and the probe find no log.
    const calls = await liveLog(page, (url, n) => (n === 1 ? stream('retry: 100\n\n', event(1), event(2)) : failure(404, 'not_found')));
    const panel = await expectStopped(page, calls);
    const log = page.getByRole('region', { name: 'Log lines' });
    await expect(log.getByText(/^mock line \d$/)).toHaveText(['mock line 1', 'mock line 2']);
    const above = await panel.getByRole('status').evaluate((s, l) => !!(s.compareDocumentPosition(l) & Node.DOCUMENT_POSITION_FOLLOWING), await log.elementHandle());
    expect(above).toBe(true);
  });
});

test.describe('a stream the server turns away once', () => {
  test.use({ allowCalls: ['503 /api/dispatches/'] });

  // Chromium retries a dropped connection itself; the viewer acts once the browser gives up, as on
  // a 503 while the server restarts or holds too many streams. Stream 1 sends two lines and ends;
  // the browser's own reconnect, stream 2, gets 503; the probe answers 200; stream 3, the viewer's
  // reconnect, repeats line 2 and ends the log.
  test('reconnects after 5 s and resumes after the last line', async ({ page }) => {
    const streams = [
      stream('retry: 100\n\n', event(1), event(2)),
      failure(503, 'unavailable'),
      stream(event(2), event(3), 'event: end\ndata: {}\n\n'),
    ];
    const calls = await liveLog(page, (url, n) => streams[n - 1] ?? { json: { items: [], nextCursor: null } });
    const log = page.getByRole('region', { name: 'Log lines' });
    await expect(log.getByText('mock line 3', { exact: true })).toBeVisible({ timeout: 15_000 });
    await expect(log.getByText(/^mock line \d$/)).toHaveText(['mock line 1', 'mock line 2', 'mock line 3']);
    const probe = calls.find((c) => c.url.searchParams.get('limit') === '1');
    const resumed = calls.filter((c) => c.url.searchParams.has('stream')).at(-1);
    expect(probe).toBeTruthy();
    expect(resumed.url.searchParams.get('after')).toBe('1:2');
    expect(resumed.at - probe.at).toBeGreaterThan(4500);
    await expect(page.getByRole('button', { name: 'Follow' })).toBeHidden();
  });
});
