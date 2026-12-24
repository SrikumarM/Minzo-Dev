// SPDX-License-Identifier: Apache-2.0
//
// A confused user on a random walk: from a seed, three walks of 40 actions each click a random
// visible link, button or tab, type odd text into a random field, open a sidebar item, press
// Escape, Enter or Tab, go back or forward, or reload. After every action the page must hold up:
// no page error, no console error but a 4xx network log, an app root with content, no
// "undefined", "NaN", "[object Object]" or stack trace on screen, typed markup shown as text, and
// nothing loading for more than 10 seconds. Destructive and irreversible actions are never chosen.
//
// The seed is MZ_CHAOS_SEED, else the number in e2e/chaos-seed.txt, else today's date (YYYYMMDD).
// web.sh passes no host variable into the browser container, so a replay writes the seed to
// e2e/chaos-seed.txt and runs this whole file again: walk 2 sees what walk 1 made.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { test, expect, as } from '../setup.mjs';
import { ALL_4XX, MARKUP, TEMPLATE, pageProblems, watch } from '../novice.mjs';

const seedFile = fileURLToPath(new URL('../chaos-seed.txt', import.meta.url));
const fromFile = () => {
  try {
    return readFileSync(seedFile, 'utf8').trim();
  } catch {
    return '';
  }
};
const SEED = Number(process.env.MZ_CHAOS_SEED || fromFile() || new Date().toISOString().slice(0, 10).replaceAll('-', '')) >>> 0;
const STEPS = 40;
const shots = (name) => fileURLToPath(new URL(`../out/shots/${name}.png`, import.meta.url));

// mulberry32: a small PRNG, so a seed replays the same choices.
function rng(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Nothing that deletes, cannot be undone, signs out, or changes how anyone signs in or what runs,
// and nothing saved for the user (theme, sidebar, stars) that later flows of a full run rely on.
const DENY = String.raw`delete|remove|revoke|purge|archive|disable|sign out|log out|end session|restore|load backup|back ?up now|rotate|reset|resync|turn off|turn on|password|update agents|update all|roll back|\bcommit\b|discard|\bqueue\b|queue run|run pipeline|run now|\bapprove\b|\breject\b|\bdeny\b|\bdecide\b|cancel run|cancel the run|\bstop\b|\brerun\b|re-run|retry stage|\bdeploy\b|redeploy|unlink|\breplace\b|\bimport\b|\bupload\b|\bbrowse\b|\block\b|\bunlock\b|take over|\benable\b|take offline|\bdrain\b|single sign-on|two-step|\bdownload\b|\binstall\b|switch to (dark|light)|(collapse|expand) sidebar|\bstar|unstar`;
const TEXTS = ['', ' ', 'x'.repeat(300), 'élan ✓ 🚀 名前', '-', '..', MARKUP, TEMPLATE, `o'neil "quoted"`, '%s %d', '   spaced   ', 'null', '0', '-1', '../up'];

// candidates marks what a user could act on now, in the topmost open dialog if there is one, and
// returns a sorted list of {key, what}. kind is 'click', 'type' or 'nav'.
const candidates = (page, kind) =>
  page.evaluate(
    ({ kind, deny }) => {
      const denied = new RegExp(deny, 'i');
      for (const e of document.querySelectorAll('[data-chaos]')) e.removeAttribute('data-chaos');
      const dialog = [...document.querySelectorAll('dialog[open]')].at(-1);
      const scope = kind === 'nav' ? document.querySelector('nav[aria-label="Main"]') : (dialog ?? document);
      if (!scope) return [];
      const visible = (el) => el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden' && !el.closest('[inert], [aria-hidden="true"], [role="status"]');
      const name = (el) => (el.getAttribute('aria-label') || el.labels?.[0]?.innerText || el.innerText || el.title || el.placeholder || el.value || '').replace(/\s+/g, ' ').trim().slice(0, 60);
      const sel =
        kind === 'type'
          ? 'textarea, input:not([type]), input[type=text], input[type=search], input[type=url], input[type=email], input[type=tel]'
          : kind === 'nav'
            ? 'a[href]'
            : 'a[href], button, [role=tab], [role=menuitem], [role=option], summary, input[type=checkbox], input[type=radio]';
      const out = [];
      for (const el of scope.querySelectorAll(sel)) {
        if (!visible(el) || el.disabled || el.readOnly || el.getAttribute('aria-disabled') === 'true') continue;
        const n = name(el);
        if (kind !== 'type') {
          if (denied.test(n) || el.matches('.danger, .text-bad') || el.closest('.danger')) continue;
          // no submit saves anything, and a toggle on a page (not in a form dialog) may save at once
          if (el.matches('button[type=submit]') || (el.matches('input, [role=switch]') && !el.closest('dialog'))) continue;
          if (el.tagName === 'A') {
            const href = el.getAttribute('href');
            const url = new URL(el.href, location.href);
            if (el.target === '_blank' || el.hasAttribute('download') || url.origin !== location.origin || url.pathname.startsWith('/api/')) continue;
            if (/^\/(backups|organization(\/sign-in|$)|approval-requests\/settings)/.test(url.pathname)) continue; // restore and settings pages
            if (href === '#') continue;
          }
        }
        out.push({ el, what: `${el.getAttribute('role') || el.tagName.toLowerCase()} "${n}"${el.tagName === 'A' ? ' ' + new URL(el.href).pathname : ''}` });
      }
      out.sort((a, b) => (a.what < b.what ? -1 : a.what > b.what ? 1 : 0));
      return out.map((c, i) => {
        c.el.setAttribute('data-chaos', String(i));
        return { key: String(i), what: c.what };
      });
    },
    { kind, deny: DENY },
  );

// enterIsSafe is false when Enter would press a denied or submit button, or submit a form.
const enterIsSafe = (page) =>
  page.evaluate((deny) => {
    const denied = new RegExp(deny, 'i');
    const a = document.activeElement;
    const bad = (b) => denied.test(b.getAttribute('aria-label') || b.innerText || '') || b.matches('.danger, .text-bad, [type=submit]');
    if (!a || a === document.body) return true;
    if (a.matches('button, a, [role=menuitem], [role=option]')) return !bad(a);
    return !a.closest('form');
  }, DENY);

const START = { admin: '/p/web', relmgr: '/p/web/pipelines', viewer: '/p/web' };

test.describe('the walk checks', () => {
  test.use({ storageState: as('viewer') });

  // a checker that finds nothing is worth nothing: plant each problem and see it reported
  test('report what they look for and pass a clean page', async ({ page }) => {
    await page.goto('/p/web');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    expect(await pageProblems(page)).toEqual([]);
    await page.evaluate(() => {
      const p = document.createElement('p');
      p.innerHTML = 'Total undefined, NaN runs, [object Object], zq49zq <b>zqx</b>';
      const trace = document.createElement('div');
      trace.textContent = 'TypeError: x is null\n    at render (http://localhost:8080/assets/index.js:1:2)';
      document.querySelector('main').append(p, trace);
    });
    const found = (await pageProblems(page)).join('\n');
    for (const want of ['"undefined"', '"NaN"', '"[object Object]"', 'stack trace', 'template ran', 'markup rendered']) expect(found).toContain(want);
  });
});

for (const [n, user] of [
  [1, 'admin'],
  [2, 'relmgr'],
  [3, 'viewer'],
]) {
  test.describe(`walk ${n} as ${user}`, () => {
    test.use({ storageState: as(user), allowCalls: ALL_4XX, allowRetry: true, allowDialogs: true, permissions: ['clipboard-read', 'clipboard-write'] });

    test(`walk ${n}: ${STEPS} random actions keep the page whole`, async ({ page }) => {
      test.setTimeout(STEPS * 15_000 + 60_000);
      const seed = (SEED + n * 7919) >>> 0;
      const next = rng(seed);
      const pick = (list) => list[Math.floor(next() * list.length)];
      console.log(`chaos: seed ${SEED}, walk ${n} as ${user} (walk seed ${seed})`);
      const errors = watch(page);
      const done = [];
      // what the walk wrote to the server, named on its step, so a replay shows it
      const wrote = [];
      page.on('request', (r) => {
        const path = new URL(r.url()).pathname;
        if (r.method() !== 'GET' && path.startsWith('/api/')) wrote.push(`${r.method()} ${path}`);
      });
      page.on('dialog', (d) => {
        done.push(`  browser asked "${d.type()}: ${d.message()}" and was answered`);
        return d.type() === 'beforeunload' ? d.accept() : d.dismiss();
      });
      await page.goto(START[user]);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0, { timeout: 10_000 });

      const act = async () => {
        const r = next();
        if (r < 0.45) {
          const list = await candidates(page, 'click');
          if (!list.length) return 'click: nothing to click';
          const c = pick(list);
          const ok = await page
            .locator(`[data-chaos="${c.key}"]`)
            .click({ timeout: 3000 })
            .then(() => true)
            .catch(() => false);
          return `click ${c.what}${ok ? '' : ' (covered or gone, skipped)'}`;
        }
        if (r < 0.65) {
          const list = await candidates(page, 'type');
          const text = pick(TEXTS);
          if (!list.length) return 'type: no field';
          const c = pick(list);
          const ok = await page
            .locator(`[data-chaos="${c.key}"]`)
            .fill(text, { timeout: 3000 })
            .then(() => true)
            .catch(() => false);
          return `type ${JSON.stringify(text.length > 20 ? text.slice(0, 8) + `...(${text.length})` : text)} into ${c.what}${ok ? '' : ' (skipped)'}`;
        }
        if (r < 0.75) {
          if (await page.locator('dialog[open]').count()) await page.keyboard.press('Escape');
          const list = await candidates(page, 'nav');
          if (!list.length) return 'sidebar: nothing (a dialog stayed open)';
          const c = pick(list);
          await page
            .locator(`[data-chaos="${c.key}"]`)
            .click({ timeout: 3000 })
            .catch(() => {});
          return `sidebar ${c.what}`;
        }
        if (r < 0.88) {
          let key = pick(['Escape', 'Enter', 'Tab', 'Tab']);
          if (key === 'Enter' && !(await enterIsSafe(page))) key = 'Tab';
          await page.keyboard.press(key);
          return `press ${key}`;
        }
        if (r < 0.95) {
          const back = next() < 0.6;
          await (back ? page.goBack({ timeout: 5000 }) : page.goForward({ timeout: 5000 })).catch(() => {});
          // Back from the first page leaves the app for the blank tab; a user would press Forward
          if (!page.url().startsWith('http')) {
            await page.goForward().catch(() => {});
            return 'go back (past the first page, then forward again)';
          }
          return back ? 'go back' : 'go forward';
        }
        await page.reload();
        return 'reload';
      };

      // check asserts the invariants after one action.
      const check = async () => {
        await expect(page.locator('[aria-busy="true"]'), 'something is still loading after 10 s').toHaveCount(0, { timeout: 10_000 });
        const url = new URL(page.url());
        expect(url.origin, 'the walk left the app').toBe('http://localhost:8080');
        expect(url.pathname, 'the walk was signed out').not.toBe('/login');
        const shown = await pageProblems(page);
        expect([...errors, ...shown]).toEqual([]);
      };

      for (let step = 1; step <= STEPS; step++) {
        try {
          done.push(`${String(step).padStart(2)}. ${await act()}  [${new URL(page.url()).pathname}]`);
          await page.waitForTimeout(250);
          if (wrote.length) done[done.length - 1] += `  wrote: ${wrote.splice(0).join(', ')}`;
          await check();
        } catch (e) {
          const path = shots(`chaos-${SEED}-walk${n}-step${step}`);
          await page.screenshot({ path, fullPage: true }).catch(() => {});
          const log = `chaos failed: seed ${SEED}, walk ${n} as ${user}, step ${step} at ${page.url()}\nscreenshot ${path}\nactions:\n${done.join('\n')}`;
          console.log(log);
          await test.info().attach('chaos actions', { body: log, contentType: 'text/plain' });
          throw e;
        }
      }
      console.log(`chaos: seed ${SEED}, walk ${n} passed:\n${done.join('\n')}`);
    });
  });
}
