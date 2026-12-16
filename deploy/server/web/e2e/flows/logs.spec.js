// SPDX-License-Identifier: Apache-2.0
//
// The jobs view and its log pane (ADR 0026): F3 / AE4, a run queued from the pipeline page streams
// its log live, "Jump to latest" appears when the reader scrolls up, and a reload mid-stream shows
// no line twice. AE8: a log line holding markup shows as text, with no dialog and no console error
// (the fixture fails on either). Then the viewer's features on a finished run: groups, search, raw
// log, task inputs, line anchors, Initialize job and Finalize job, and the phone's two screens.
import { test, expect, as, seed, shot } from '../setup.mjs';

test.use({ storageState: as('admin') });

const jobsTab = (page) => page.getByRole('button', { name: 'Jobs', exact: true });
const list = (page) => page.getByRole('navigation', { name: 'Jobs' });
const pane = (page) => page.getByRole('region', { name: 'Log', exact: true });
const lines = (page) => page.getByRole('region', { name: 'Log lines' });

// open the Jobs tab of a seeded run and pick the step whose name matches
async function openStep(page, runKey, step) {
  await page.goto(`/runs/${seed().runs[runKey].id}`);
  await jobsTab(page).click();
  await list(page).getByRole('button', { name: step }).click();
}

test('slow-log streams live, shows Jump to latest on scroll, survives a reload and shows markup as text', async ({ page }) => {
  await page.goto(`/p/web/pipelines/${seed().pipelines['slow-log']}`);
  await page.getByRole('button', { name: 'Run pipeline' }).click();
  const dialog = page.getByRole('dialog', { name: 'Run slow-log' });
  await expect(dialog.getByText('This branch declares no parameters.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Queue run' }).click();
  await expect(page).toHaveURL(/\/runs\/\d+$/);
  await jobsTab(page).click();

  const log = lines(page);
  const latest = page.getByRole('button', { name: 'Jump to latest' });
  const line = (n) => log.getByText(`slow line ${n}`, { exact: true });
  await expect(line(3)).toBeVisible({ timeout: 30_000 });
  await expect(latest).toBeHidden();
  const markup = log.getByText('<img src=x onerror=alert(1)>', { exact: true });
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
  await expect(line(8)).toBeVisible();

  // Once the lines pass the frame, scrolling up lets go of the newest line.
  await expect(line(35)).toBeAttached({ timeout: 30_000 });
  await log.evaluate((el) => el.scrollTo(0, 0));
  await expect(latest).toBeVisible();
  await expect(line(40)).toBeAttached();
  expect(await log.evaluate((el) => el.scrollTop)).toBe(0);
  await latest.click();
  await expect(latest).toBeHidden();
  expect(await log.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);

  await page.reload();
  await jobsTab(page).click();
  await expect(line(45)).toBeAttached();
  // The page follows the running step; one the reader opened stays open when the job moves on.
  await list(page).getByRole('button', { name: /Print slowly/ }).click();
  await expect(line(45)).toBeAttached();
  const ids = () => log.locator('[data-line]').evaluateAll((els) => els.map((e) => e.dataset.line));
  let seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await shot(page, 'jobs-live');

  await expect(line(60)).toBeAttached({ timeout: 30_000 });
  await expect(latest).toBeHidden({ timeout: 15_000 });
  seen = await ids();
  expect(new Set(seen).size).toBe(seen.length);
  await expect(log.getByText(/^slow line \d+$/)).toHaveCount(60);
  await expect(markup).toBeAttached();
  await expect(log.locator('img')).toHaveCount(0);
});

test('a job shows its header lines, its steps list Initialize job and Finalize job muted, and a group folds', async ({ page }) => {
  const run = seed().runs.params;
  await page.goto(`/runs/${run.id}`);
  await jobsTab(page).click();
  const nav = list(page);
  await expect(nav.getByRole('heading', { name: `Jobs in run #${run.buildNumber}` })).toBeVisible();

  // The job itself: the dispatch header as numbered lines.
  await nav.locator('[data-row]').filter({ hasText: 'Default' }).click();
  const job = pane(page).getByRole('region', { name: 'Job details' });
  await expect(job.getByText(/^Pool: /)).toBeVisible();
  await expect(job.getByText(/^Agent: /)).toBeVisible();
  await expect(job.getByText(/^Started: /)).toBeVisible();
  await expect(job.getByText(/^Duration: /)).toBeVisible();
  await shot(page, 'jobs-job');

  const finalize = nav.getByRole('button', { name: /Finalize job/ });
  await expect(finalize).toBeVisible();
  await expect(nav.getByRole('button', { name: /Initialize job/ })).toBeVisible();

  // Initialize job: both groups start collapsed, and a group opens and closes.
  await nav.getByRole('button', { name: /Initialize job/ }).click();
  await expect(pane(page).getByRole('heading', { name: 'Initialize job' })).toBeVisible();
  const log = lines(page);
  const groups = log.locator('[data-kind="group"]');
  await expect(groups).toHaveCount(2);
  const preparation = groups.first().locator('[aria-expanded]');
  await expect(preparation).toHaveAttribute('aria-expanded', 'false');
  await expect(groups.nth(1).locator('[aria-expanded]')).toHaveAttribute('aria-expanded', 'false');
  const timeout = log.getByText(/^Job timeout: \d+ minutes$/);
  await expect(timeout).toHaveCount(0);
  await shot(page, 'jobs-groups-collapsed');
  await preparation.click();
  await expect(preparation).toHaveAttribute('aria-expanded', 'true');
  await expect(timeout).toBeVisible();
  await preparation.click();
  await expect(timeout).toHaveCount(0);

  // The menu expands and collapses every group.
  const menu = pane(page).getByRole('button', { name: 'Log actions' });
  await menu.click();
  await page.getByRole('menuitem', { name: 'Expand all groups' }).click();
  await expect(timeout).toBeVisible();
  await expect(log.getByText(/^Variables:$/)).toBeVisible();
  await shot(page, 'jobs-groups-expanded');
  await menu.click();
  await page.getByRole('menuitem', { name: 'Collapse all groups' }).click();
  await expect(timeout).toHaveCount(0);

  // A step: section and command lines have their own look, the prefix is hidden.
  await nav.getByRole('button', { name: /Show parameters/ }).click();
  await expect(log.locator('[data-kind="section"]').first()).toHaveText(/^\dStarting: Show parameters$/);
  await expect(log.locator('[data-kind="command"]').first()).toContainText('web-01');
  await shot(page, 'jobs-step');
  await finalize.click();
  await expect(pane(page).getByRole('heading', { name: 'Finalize job' })).toBeVisible();
  await expect(log.getByText(/^Result: /)).toBeVisible();
});

test('the log options hold for every step and, with the view and the step, over a reload', async ({ page }) => {
  const { id } = seed().runs.params;
  await openStep(page, 'params', /Show parameters/);
  const log = lines(page);
  const choose = async (name) => {
    await pane(page).getByRole('button', { name: 'Log actions' }).click();
    await page.getByRole('menuitem', { name }).click();
  };
  await choose('Show timestamps');
  await choose('Do not wrap lines'); // they wrap by default
  await choose('Expand all groups');

  // Initialize job starts folded on its own, so an open group shows the choice came along
  const same = async () => {
    await expect(pane(page).getByRole('heading', { name: 'Initialize job' })).toBeVisible();
    await expect(log.getByText(/Job timeout: \d+ minutes$/)).toBeVisible();
    await expect(log.locator('time').first()).toBeVisible();
    await pane(page).getByRole('button', { name: 'Log actions' }).click();
    await expect(page.getByRole('menuitem', { name: 'Hide timestamps' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: 'Wrap lines', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
  };
  await list(page).getByRole('button', { name: /Initialize job/ }).click();
  await same();
  await page.reload();
  await same();

  // a group closed by hand stays closed in its step
  const header = log.locator('[data-kind="group"]').first().locator('[aria-expanded]');
  await header.click();
  await list(page).getByRole('button', { name: /Finalize job/ }).click();
  await list(page).getByRole('button', { name: /Initialize job/ }).click();
  await expect(header).toHaveAttribute('aria-expanded', 'false');

  const view = (name) => page.getByRole('button', { name, exact: true });
  for (const name of ['Jobs', 'Stages']) {
    await view(name).click();
    await page.reload();
    await expect(view(name)).toHaveAttribute('aria-pressed', 'true');
  }

  // a fresh visit starts over
  await view('Jobs').click();
  await page.goto('/overview');
  await page.goto(`/runs/${id}`);
  await expect(view('Stages')).toHaveAttribute('aria-pressed', 'true');
  await jobsTab(page).click();
  await list(page).getByRole('button', { name: /Initialize job/ }).click();
  await expect(log.locator('[data-kind="group"]')).toHaveCount(2);
  await expect(log.locator('time')).toHaveCount(0);
});

test('search counts the hits, jumps between them and opens the group that holds one', async ({ page }) => {
  await openStep(page, 'params', /Initialize job/);
  const log = lines(page);
  await expect(log.locator('[data-kind="group"]')).toHaveCount(2);
  await expect(log.getByText(/^Job timeout: /)).toHaveCount(0);

  await page.getByRole('button', { name: 'Search this log' }).click();
  const search = page.getByRole('search');
  const box = search.getByRole('searchbox', { name: 'Search in this log' });
  await expect(box).toBeFocused();
  await box.fill('job timeout');
  // The one hit sits in a group that was folded: the jump unfolds it and marks the text.
  await expect(search.getByRole('status')).toHaveText('1 of 1');
  await expect(log.getByText(/^Job timeout: /)).toBeVisible();
  await expect(log.locator('mark')).toHaveText('Job timeout');
  await expect(log.locator('[data-kind="group"]').first().locator('[aria-expanded]')).toHaveAttribute('aria-expanded', 'true');

  await box.fill('agent');
  const count = search.getByRole('status');
  await expect(count).toHaveText(/^1 of \d+$/);
  const total = Number(/of (\d+)/.exec(await count.textContent())[1]);
  expect(total).toBeGreaterThan(2);
  await search.getByRole('button', { name: 'Next match' }).click();
  await expect(count).toHaveText(`2 of ${total}`);
  await box.press('Enter');
  await expect(count).toHaveText(`3 of ${total}`);
  await box.press('Shift+Enter');
  await expect(count).toHaveText(`2 of ${total}`);
  await search.getByRole('button', { name: 'Previous match' }).click();
  await expect(count).toHaveText(`1 of ${total}`);
  await search.getByRole('button', { name: 'Previous match' }).click();
  await expect(count).toHaveText(`${total} of ${total}`);
  await shot(page, 'jobs-search');

  await box.fill('no such text anywhere');
  await expect(count).toHaveText('No matches');
  await box.press('Escape');
  await expect(search).toHaveCount(0);
  await expect(log.locator('mark')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Search this log' })).toBeFocused();

  // "/" opens the bar again from anywhere in the page that is not a field.
  await page.locator('main').click({ position: { x: 4, y: 4 } });
  await page.keyboard.press('/');
  await expect(box).toBeFocused();
});

test('View raw log is the format=raw download of the step, with timestamps when asked', async ({ page }) => {
  await openStep(page, 'params', /Show parameters/);
  const raw = pane(page).getByRole('link', { name: 'View raw log' });
  await expect(raw).toHaveAttribute('href', /^\/api\/dispatches\/\d+\/logs\?format=raw&step=\d+$/);
  // a 401 or 404 must not replace the page with JSON, so the link opens a new tab
  await expect(raw).toHaveAttribute('target', '_blank');
  await expect(raw).toHaveAttribute('rel', /noopener/);
  const res = await page.request.get(await raw.getAttribute('href'));
  expect(res.status()).toBe(200);
  expect(res.headers()['content-disposition']).toContain('attachment');
  expect(await res.text()).toContain('##[section]Starting: Show parameters');

  await pane(page).getByRole('button', { name: 'Log actions' }).click();
  await page.getByRole('menuitem', { name: 'Show timestamps' }).click();
  await expect(raw).toHaveAttribute('href', /&ts=1$/);
  await expect(lines(page).locator('time').first()).toHaveText(/^\d\d:\d\d:\d\d\.\d{3}$/);
  const stamped = await (await page.request.get(await raw.getAttribute('href'))).text();
  expect(stamped).toMatch(/^\d{4}-\d\d-\d\dT[\d:.]+Z ##\[section\]Starting: Show parameters/m);
  await pane(page).getByRole('button', { name: 'Log actions' }).click();
  await expect(page.getByRole('menuitem', { name: 'Download log' })).toHaveAttribute('href', /format=raw&step=\d+&ts=1$/);
  await expect(page.getByRole('menuitem', { name: 'Download log' })).toHaveAttribute('target', '_blank');
});

test('View task inputs lists the step inputs as a table and shows a masked value as ***', async ({ page }) => {
  const id = seed().runs.params.id;
  await page.route(`**/api/runs/${id}/timeline?*`, async (route) => {
    const timeline = await (await route.fetch()).json();
    for (const d of timeline.stages.flatMap((s) => s.jobs.flatMap((j) => j.dispatches))) {
      for (const st of d.steps) if (st.name === 'Show parameters') st.inputs = { script: 'echo "$TOKEN"', token: '***' };
    }
    await route.fulfill({ json: timeline });
  });
  await openStep(page, 'params', /Show parameters/);
  const button = pane(page).getByRole('button', { name: 'View task inputs' });
  await button.click();
  const dialog = page.getByRole('dialog', { name: 'Task inputs' });
  const table = dialog.getByRole('region', { name: 'Task inputs' });
  await expect(table.getByRole('row')).toHaveCount(3);
  await expect(table.getByRole('row', { name: /^token \*\*\*$/ })).toBeVisible();
  await expect(table.getByRole('rowheader', { name: 'script' })).toBeVisible();
  await shot(page, 'jobs-inputs');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toHaveCount(0);

  // A step with no inputs has the button disabled.
  await list(page).getByRole('button', { name: /Initialize job/ }).click();
  await expect(button).toBeDisabled();
});

test('a link to #step=N&line=M opens that step and marks the line; each line number copies its link', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const run = seed().runs.params;
  const timeline = await (await page.request.get(`/api/runs/${run.id}/timeline`)).json();
  const step = timeline.stages[0].jobs[0].dispatches[0].steps.find((s) => s.name === 'Show parameters');
  await page.goto(`/runs/${run.id}#step=${step.seq}&line=2`);
  await jobsTab(page).click();
  await expect(pane(page).getByRole('heading', { name: 'Show parameters' })).toBeVisible();
  const marked = lines(page).locator('[aria-current="true"]');
  await expect(marked).toHaveCount(1);
  await expect(marked).toHaveAttribute('data-line', `${step.seq}:2`);

  // The line's number is its copy-link button.
  const target = lines(page).locator(`[data-line="${step.seq}:3"]`);
  await target.hover();
  await target.getByRole('button', { name: '3' }).click();
  await expect(page.getByText('Link copied')).toBeVisible();
  const url = await page.evaluate(() => navigator.clipboard.readText());
  expect(url).toBe(`http://localhost:8080/runs/${run.id}#step=${step.seq}&line=3`);

  // Opening that link in the same page (a hash change) moves the mark.
  await page.evaluate((hash) => (location.hash = hash), `#step=${step.seq}&line=3`);
  await expect(marked).toHaveAttribute('data-line', `${step.seq}:3`);
});

test('an error issue opens its step at the ##[error] line', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.broken.id}`);
  await page.getByRole('button', { name: 'Run unit tests: Unit tests failed: 3 of 120' }).click();
  const marked = lines(page).locator('[aria-current="true"]');
  await expect(marked).toHaveCount(1);
  await expect(marked).toHaveAttribute('data-kind', 'error');
  await expect(marked).toContainText('Unit tests failed: 3 of 120');
  // The failed job names the issue and opens the step.
  await jobsTab(page).click();
  await list(page).locator('[data-row]').filter({ hasText: 'Default' }).click();
  await pane(page).getByRole('button', { name: /Run unit tests: Unit tests failed/ }).click();
  await expect(pane(page).getByRole('heading', { name: 'Run unit tests' })).toBeVisible();
});

test.describe('at 360px', () => {
  test.use({ viewport: { width: 360, height: 740 } });

  test('the list and the pane are two screens, with a back button, and the page does not scroll sideways', async ({ page }) => {
    await page.goto(`/runs/${seed().runs.params.id}`);
    await jobsTab(page).click();
    const sideways = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    await expect(list(page)).toBeVisible();
    await expect(pane(page)).toBeHidden();
    expect(await sideways()).toBeLessThanOrEqual(0);
    await shot(page, 'jobs-phone-list', [{ width: 360, height: 740 }]);

    await list(page).getByRole('button', { name: /Show parameters/ }).click();
    await expect(pane(page)).toBeVisible();
    await expect(list(page)).toBeHidden();
    await expect(lines(page).locator('[data-kind="section"]').first()).toBeVisible();
    expect(await sideways()).toBeLessThanOrEqual(0);
    // The toolbar is in the menu; the line numbers use a 3-character gutter.
    await expect(pane(page).getByRole('link', { name: 'View raw log' })).toBeHidden();
    await pane(page).getByRole('button', { name: 'Log actions' }).click();
    await expect(page.getByRole('menuitem', { name: 'Copy link' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: 'Download log' })).toBeVisible();
    await page.keyboard.press('Escape');
    expect(await lines(page).evaluate((el) => el.style.getPropertyValue('--gw'))).toBe('3ch');
    await shot(page, 'jobs-phone-pane', [{ width: 360, height: 740 }]);

    await pane(page).getByRole('button', { name: 'Back to jobs' }).click();
    await expect(list(page)).toBeVisible();
    await expect(pane(page)).toBeHidden();
  });
});

test('arrow keys move through the list and Enter opens a step', async ({ page }) => {
  await page.goto(`/runs/${seed().runs.params.id}`);
  await jobsTab(page).click();
  const rows = list(page).locator('[data-row]');
  await rows.first().focus();
  await page.keyboard.press('ArrowDown');
  await expect(rows.nth(1)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  const open = list(page).locator('[aria-current="true"]');
  await expect(open).toHaveCount(1);
  await expect(pane(page).getByRole('heading', { level: 2 })).toBeVisible();
});

// R26, AE3 (KTD13): the log of a running dispatch, with every log request answered by mock. The
// params run's timeline is rewritten so its first dispatch runs at its first step, which makes the
// viewer stream and open that step. answer(url, n) gives the route.fulfill options for the n-th
// stream request, or for the ?limit=1 probe with n 0.
async function liveLog(page, answer) {
  const id = seed().runs.params.id;
  await page.route(`**/api/runs/${id}/timeline?*`, async (route) => {
    const timeline = await (await route.fetch()).json();
    const d = timeline.stages[0].jobs[0].dispatches[0];
    Object.assign(d, { status: 'running', result: '' });
    for (const s of d.steps) Object.assign(s, s.seq === 1 ? { status: 'running', result: undefined } : { status: 'completed', result: 'Succeeded' });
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
  await jobsTab(page).click();
  return calls;
}

const failure = (status, code) => ({ status, json: { error: { code, message: `injected ${code}` } } });
const event = (n) => `event: log\nid: 1:${n}\ndata: ${JSON.stringify({ stepSeq: 1, lineNo: n, ts: '2026-10-23T08:00:00Z', text: `mock line ${n}` })}\n\n`;
const stream = (...events) => ({ status: 200, contentType: 'text/event-stream', body: events.join('') });

async function expectStopped(page, calls) {
  const panel = pane(page);
  await expect(panel.getByRole('status')).toHaveText('This log is not available');
  await expect(page.getByRole('button', { name: 'Jump to latest' })).toBeHidden();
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
    const log = lines(page);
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
    const log = lines(page);
    await expect(log.getByText('mock line 3', { exact: true })).toBeVisible({ timeout: 15_000 });
    await expect(log.getByText(/^mock line \d$/)).toHaveText(['mock line 1', 'mock line 2', 'mock line 3']);
    const probe = calls.find((c) => c.url.searchParams.get('limit') === '1');
    const resumed = calls.filter((c) => c.url.searchParams.has('stream')).at(-1);
    expect(probe).toBeTruthy();
    expect(resumed.url.searchParams.get('after')).toBe('1:2');
    expect(resumed.at - probe.at).toBeGreaterThan(4500);
    await expect(page.getByRole('button', { name: 'Jump to latest' })).toBeHidden();
  });
});

test('the bar between the jobs and the log changes their widths, also on a zoomed page, and is kept', async ({ page }) => {
  await page.goto(`/runs/${seed().runs['deploy-halt'].id}`);
  await jobsTab(page).click();
  const bar = page.getByRole('separator', { name: 'Width of the jobs list' });
  const width = async () => (await list(page).boundingBox()).width;
  const drag = async (dx) => {
    await bar.hover({ position: { x: 2, y: 100 } }); // scrolls to the bar and waits until it holds still
    const b = await bar.boundingBox();
    await page.mouse.down();
    await page.mouse.move(b.x + 2 + dx, b.y + 100, { steps: 5 });
    await page.mouse.up();
  };
  await expect(lines(page).getByText(/^Duration/)).toBeVisible(); // the log's first scroll is over
  const first = await width();
  await drag(120);
  expect(Math.abs((await width()) - first - 120)).toBeLessThanOrEqual(3);
  await shot(page, 'jobs-split');

  const kept = await width();
  await page.reload();
  await jobsTab(page).click();
  expect(Math.abs((await width()) - kept)).toBeLessThanOrEqual(1);
  await bar.focus();
  await page.keyboard.press('ArrowLeft');
  expect(await width()).toBeLessThan(kept);

  await drag(-2000); // neither side can be dragged away
  expect(await width()).toBeGreaterThanOrEqual(199);
  await drag(2000);
  expect((await pane(page).boundingBox()).width).toBeGreaterThanOrEqual(318);
  await bar.dblclick();
  expect(Math.abs((await width()) - first)).toBeLessThanOrEqual(1);

  await page.evaluate(() => {
    document.documentElement.style.zoom = '0.75';
  });
  const small = await width();
  await drag(90);
  expect(Math.abs((await width()) - small - 90)).toBeLessThanOrEqual(3);

  await page.setViewportSize({ width: 360, height: 740 });
  await expect(bar).toBeHidden();
});
