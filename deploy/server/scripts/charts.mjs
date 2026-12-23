// SPDX-License-Identifier: Apache-2.0
//
// Draws every Mermaid chart of the Guide pages into a light and a dark SVG, named by the chart's
// guide.ChartID (the first 16 hex digits of the SHA-256 of its source), for scripts/charts.sh.
// The app's CSP refuses the inline styles Mermaid writes while it draws, so the Guide shows these
// files as images instead of drawing in the page. The labels are measured in Arial, which the
// image keeps, so they fit on any system with Arial or a metric twin such as Liberation Sans.
// usage: node charts.mjs <docs dir> <out dir>
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { chromium } from 'playwright-core';

const [docs, out] = process.argv.slice(2);
const font = 'Arial, Helvetica, sans-serif';

// The palettes follow the app's tokens (web/src/app.css): ink on panel, the rule and edge greys,
// the live blue for lines.
const themes = {
  light: { background: '#ffffff', primaryColor: '#f0f2f5', primaryBorderColor: '#5d697e', primaryTextColor: '#0f1a2e', lineColor: '#4f5d73', secondaryColor: '#e7edfc', tertiaryColor: '#f5f6f8', clusterBkg: '#f5f6f8', clusterBorder: '#cfd6de', edgeLabelBackground: '#ffffff', noteBkgColor: '#fbf1dd', noteBorderColor: '#9a6200', noteTextColor: '#0f1a2e', actorBkg: '#f0f2f5', actorBorder: '#5d697e', signalColor: '#4f5d73', textColor: '#0f1a2e', titleColor: '#0f1a2e' },
  dark: { darkMode: true, background: '#121a2c', primaryColor: '#182239', primaryBorderColor: '#94a1ba', primaryTextColor: '#e7ecf5', lineColor: '#a8b4ca', secondaryColor: '#1b2a52', tertiaryColor: '#0a0f1c', clusterBkg: '#0a0f1c', clusterBorder: '#33415f', edgeLabelBackground: '#121a2c', noteBkgColor: '#3a2c10', noteBorderColor: '#e3b04b', noteTextColor: '#e7ecf5', actorBkg: '#182239', actorBorder: '#94a1ba', signalColor: '#a8b4ca', textColor: '#e7ecf5', titleColor: '#e7ecf5' },
};

// charts finds the ```mermaid fences of a page the way the Guide's parser reads a code block: the
// fence's own indent comes off each line, and the lines are joined by "\n".
function charts(src) {
  const lines = src.split('\n');
  const found = [];
  for (let i = 0; i < lines.length; i++) {
    const t = lines[i].trimStart();
    const fence = t.match(/^`{3,}/)?.[0];
    if (!fence) continue;
    const indent = lines[i].length - t.length;
    const text = [];
    let j = i + 1;
    for (; j < lines.length; j++) {
      const c = lines[j].trim();
      if (c.startsWith(fence) && c.replaceAll('`', '') === '') break;
      const l = lines[j];
      text.push(l.slice(Math.min(indent, l.length - l.trimStart().length)));
    }
    if (t.slice(fence.length).trim() === 'mermaid') found.push(text.join('\n'));
    i = j;
  }
  return found;
}

const pages = fs.readdirSync(docs, { recursive: true }).filter((f) => f.endsWith('.md')).sort();
const sources = new Map();
for (const f of pages) for (const text of charts(fs.readFileSync(path.join(docs, f), 'utf8'))) sources.set(createHash('sha256').update(text).digest('hex').slice(0, 16), { f, text });

const browser = await chromium.launch();
const page = await browser.newPage();
await page.setContent(`<!doctype html><body style="margin:0;font-family:${font}"></body>`);
await page.addScriptTag({ path: path.resolve(process.env.MERMAID, "dist/mermaid.min.js") });
fs.mkdirSync(out, { recursive: true });
let failed = 0;
for (const [theme, themeVariables] of Object.entries(themes)) {
  await page.evaluate(
    ([themeVariables, font]) =>
      mermaid.initialize({
        startOnLoad: false, theme: 'base', securityLevel: 'strict', maxTextSize: 500000, fontFamily: font,
        themeVariables: { ...themeVariables, fontFamily: font, fontSize: '15px' },
        flowchart: { useMaxWidth: false }, sequence: { useMaxWidth: false }, er: { useMaxWidth: false }, state: { useMaxWidth: false }, class: { useMaxWidth: false },
      }),
    [themeVariables, font],
  );
  for (const [id, { f, text }] of sources) {
    const res = await page.evaluate(async ([id, text]) => {
      // Mermaid's shapes take their control points from Math.random; a seeded generator, started
      // again for each chart, keeps an unchanged chart's file byte for byte the same.
      let seed = 1;
      Math.random = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
      try {
        const { svg } = await mermaid.render(id, text);
        // Mermaid's HTML labels come out as HTML (<br>, not <br/>), which an SVG shown as an image must
        // not hold: serialize the parsed chart as XML, and refuse what still does not parse as SVG.
        const host = document.createElement('div');
        host.innerHTML = svg;
        const xml = new XMLSerializer().serializeToString(host.firstElementChild);
        if (new DOMParser().parseFromString(xml, 'image/svg+xml').querySelector('parsererror')) return { err: 'the drawn chart is not well-formed SVG' };
        return { svg: xml };
      } catch (e) {
        return { err: String(e?.message || e).slice(0, 300) };
      }
    }, [`c${id}`, text]);
    if (res.err) {
      failed++;
      console.error(`FAIL ${f} ${id} ${theme}: ${res.err}`);
      continue;
    }
    // A fixed size from the viewBox, so the <img> knows how big the chart is; the page scales it down.
    const [, , w, h] = res.svg.match(/viewBox="([^"]+)"/)[1].split(/\s+/).map(Number);
    const svg = res.svg.replace(/^<svg([^>]*)>/, (_, a) => `<svg${a.replace(/\s(width|height|style)="[^"]*"/g, '')} width="${Math.ceil(w)}" height="${Math.ceil(h)}">`);
    // Geometry to a tenth of a pixel, which no screen shows, and without the edges' data-points, which
    // only Mermaid's own scripts read: the files shrink to about a third.
    const lean = svg
      .replace(/\sdata-points="[^"]*"/g, '')
      .replace(/\s(d|points|transform|x|y|x1|y1|x2|y2|cx|cy|r|rx|ry|width|height|viewBox)="([^"]*)"/g, (_, k, v) => ` ${k}="${v.replace(/-?\d+\.\d+(e-?\d+)?/g, (n) => String(Math.round(Number(n) * 10) / 10))}"`);
    fs.writeFileSync(path.join(out, `${id}-${theme}.svg`), lean);
  }
}
console.error(`${sources.size} charts from ${pages.length} pages, ${failed} failed`);
await browser.close();
process.exit(failed ? 1 : 0);
