# Minzo Dev design boards, local copy

The current design canvas, unpacked from its saved export
`Minzo Dev Dashboard Redesign.html`. 26 boards.

## Open it

```sh
cd design/dashboard
python -m http.server 8000
```

Then <http://localhost:8000/>. Every board is listed twice:

- **Snapshot** — the board as the canvas rendered it. One finished page with its
  styles and fonts inside it, so it also opens straight from disk.
- **Source** — the artboard itself, loops and data intact, rendered by the
  canvas's own runtime. This one needs the folder served, because the runtime
  fetches `Side.dc.html` and `Top.dc.html` beside it.

## What is here

| Path | What it is |
|---|---|
| `index.html` | the board index, written by `extract.js` |
| `boards/` | 26 rendered snapshots, numbered in canvas order |
| `project/*.dc.html` | the 26 artboard sources, under the names the canvas used |
| `project/support.js` | the canvas runtime itself, 55 KB, out of the export |
| `project/theme.css` | the shared light and dark tokens |
| `project/fonts/`, `project/fonts.css` | Geist and Geist Mono, 182 woff2 files |
| `project/vendor/` | react and react-dom UMD, as the runtime loaded them |
| `extract.js` | the unpacker: `node extract.js "<export>.html"` |
| `old-agenthall-sources/` | the earlier AgentHall recreation, superseded |

Everything is offline: no CDN, no Google Fonts request.

`extract.js` deletes and rewrites `boards/`, `project/` and `index.html` every
run, so to move to a newer export, save it into this folder and run it again
with that file name. Anything edited by hand in `project/` is lost when you do,
so copy it out first.

## How the export is put together

One HTML holding each board gzipped in a `__bundler/manifest`, and each board is
itself a bundle: its own source in `__bundler/template`, its resources in its own
manifest, and `__bundler/ext_resources` mapping the ids back to the paths and
URLs the source asked for. `extract.js` walks both levels and puts the names
back, including the font urls inlined into each board's `<style>`.

## Worth knowing

- The product was renamed **Minzo Dev**, and the mark is settled: board 05,
  "ring-o colour options", makes the **o** in Minzo a status ring with a dot.
  That supersedes the AgentHall logo sheet in `old-agenthall-sources/`.
- The export carries no `canvas.json`, so board positions and the canvas notes
  are not here. Board file names come from a title-to-name table at the top of
  `extract.js`; a board added to the canvas later lands under a name derived
  from its title until that table names it.
