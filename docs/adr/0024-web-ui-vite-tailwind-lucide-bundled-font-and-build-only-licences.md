# ADR 0024: The web UI builds with Vite and Tailwind CSS v4, icons come from lucide-react, two OFL-1.1 typefaces ship with the bundle, and the licence lint treats shipped and build-only packages apart

> Status: Accepted for milestone M14c. Supersedes the toolchain and font decisions of [ADR 0021](0021-web-ui-spa-embed-and-live-logs.md) ("Toolchain" except the Docker rules, and "Design and type"). Builds on ADR 0021 (embedding, serving, CSP, polling, browser tests, all unchanged) and [ADR 0022](0022-roles-own-scope-robots-audit-chain-and-guide.md) (the screens and behaviours M14b added).

This record explains how M14c rebuilds the SPA in `web/` on Vite and Tailwind CSS v4, which packages it adds and why, how the bundle stays inside the unchanged Content-Security-Policy, how the typefaces are packaged, how the licence lint now separates what users receive from what only runs in the build image, and how the browser flows move off class locators. It is for anyone changing `web/`, `scripts/web.sh`, `deploy/server.Dockerfile`, `NOTICE` or `internal/lint/npm_license_test.go`. The product rules are in the plan ([2026-10-23-2156](../plans/2026-10-23-2156-feat-web-ui-vite-tailwind-rewrite-plan.md)); the look is in [web-ui.md](../web-ui.md) section 19.

**Status:** Accepted (2026-10-23)

## Context

- ADR 0021 built the SPA with one `esbuild.build` call in `web/build.mjs`, allowed only `react` and `react-dom` at runtime, drew every icon in house and used system fonts only, because common UI fonts carry OFL-1.1, outside the allowed four licences. It rejected Vite as a bundler and plugin chain one esbuild call did not need.
- M14b kept those limits: 22 screens, a 2,032-line stylesheet plus five screen stylesheets, and a humanist system font stack that renders as an office face on Windows and as a different face in the Linux Playwright image. The user rejected the result as "old form filling" and asked for React, Vite and Tailwind by name.
- The CSP in `web/embed.go` is `script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'` with no nonce. `index.html` is embedded and ETag-cached, so a per-response nonce is impossible. Any inline script, `<style>` element or `style` attribute is refused, and the flows fail on the console error.
- Builds run only in `node:24.21.0-trixie-slim` through `scripts/web.sh` and the web stage of `deploy/server.Dockerfile`, with `npm ci --ignore-scripts`. `web/` goes into the container without `dist/`; `web/dist/.gitkeep` is committed so `go:embed all:dist` always matches.
- The lint reads `web/package-lock.json`: every package must carry MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause, and every package without `"dev": true` must be named in `NOTICE`. npm writes every optional platform package into the lockfile, whatever the host.
- The registry on 2026-10-23: Vite 8.3.5 (engines `^20.19.0 || >=22.12.0`, Rolldown and Oxc inside, Lightning CSS as its CSS minifier), Tailwind CSS and `@tailwindcss/vite` 4.3.3, lucide-react 1.61.0 (ISC), `@fontsource-variable/archivo` 5.3.0 and `@fontsource-variable/jetbrains-mono` 5.3.0 (OFL-1.1). The build-only closure carries `lightningcss` and eleven `lightningcss-*` platform packages under MPL-2.0, and `tslib` under 0BSD, bundled inside `@tailwindcss/oxide-wasm32-wasi`. Everything else in the closure carries an allowed licence.
- The browser flows read the page by role, label and text, except four class reads: `.chain`, `.log-mark`, `toHaveClass(/log-error/)` and `.guide-status`. M15 brings the flow count from 44 to 47.

## Decision

**Toolchain**

- The SPA builds with Vite 8 and is styled with Tailwind CSS v4 through `@tailwindcss/vite`, its only plugin. Source stays JavaScript with JSX on `react` and `react-dom` 19.3.0. `web/build.mjs` and the direct `esbuild` dependency go.
- JSX compiles with Vite's built-in Oxc transform, set explicitly to `oxc.jsx: { runtime: 'automatic', importSource: 'react' }`. No `@vitejs/plugin-react`: its value is Fast Refresh on a dev server, builds run only in Docker, and its Babel chain pulls `caniuse-lite` under CC-BY-4.0.
- `web/vite.config.js` sets `publicDir: false`, `build.outDir: 'dist'`, `build.assetsInlineLimit: 0`, `build.cssCodeSplit: false` and `build.modulePreload: { polyfill: false }`. `web/index.html` is the Vite entry. The output is `dist/index.html`, one hashed JS chunk, one hashed stylesheet and the font files under `dist/assets`, which `web/embed.go` serves as immutable, unchanged. No `import()` appears in `src/` (TD-110).
- The `build` script is `node --test 'src/lib/*.test.js' && vite build && node --test dist.test.mjs`. `web/dist.test.mjs` fails the build when `dist/index.html` holds a `<script>` without `src`, a `<style>` element or a `style=` attribute, when `dist/assets` holds more than one `.js` or `.css`, or when a stylesheet holds `url(data:`. The same check runs in `scripts/web.sh build` and in the server image build.
- `.gitkeep` survives because the build never sees it: `scripts/web.sh` streams `web/` in without `dist/`, `.dockerignore` drops `web/dist`, and `web.sh build` keeps its host-side delete that spares `.gitkeep`. Vite's default `emptyOutDir` stays on, so a stale hashed file never ships.
- The smoke flow's parts page (`web/e2e/parts.jsx`), which esbuild bundled at test time, is built in memory with Vite's JavaScript `build` API and the project's `vite.config.js`, so it gets the same Tailwind output as the SPA and no second bundler stays.
- `scripts/web.sh` keeps its `lock`, `build` and `e2e` commands and its Node tag; `deploy/server.Dockerfile` does not change. The Playwright image's `npm ci` now also installs the build packages it does not use.

**Libraries**

- Runtime dependencies are `react`, `react-dom`, `lucide-react`, `@fontsource-variable/archivo` and `@fontsource-variable/jetbrains-mono`. Dev dependencies are `vite`, `tailwindcss`, `@tailwindcss/vite` and `@playwright/test`. Exact versions, with the lockfile regenerated only through `scripts/web.sh lock`.
- Icons are lucide-react at 16px with a 1.5 stroke, rendered through the existing `Glyph` component, whose name map now points at Lucide components with `aria-hidden`. The product mark, the status lamps and the stage-graph track stay house-drawn.
- No component, primitive, router, data-fetching, state, class-merging or CSS-in-JS library. Dialogs and side sheets stay on native `<dialog>`, the overflow menu on the Popover API, and selects, tabs, tables and toasts stay house components with their current props, ARIA and keyboard behaviour. Radix is ruled out by the CSP, because its scroll lock injects a `<style>` element. The house router and `usePoll` stay.

**Styling and tokens**

- One stylesheet, `web/src/app.css`, imports `tailwindcss` with `source(".")`, so only `web/src` is scanned: the repository's `.gitignore` is not in the build container, and automatic detection would read `e2e/`.
- The design tokens of web-ui.md section 19 are plain CSS variables (`--ground`, `--surface`, `--ink`, `--accent`, the three signals, their tints and the derived steps) declared once for light and once under `prefers-color-scheme: dark`. `@theme inline` maps them to Tailwind colours after clearing the default palette, and sets the five type sizes, three radii, one floating shadow and the `sm` (640px) and `shell` (900px) breakpoints. Components use token utilities and no `dark:` variant.
- The base layer sets the focus ring (2px Enamel, 2px offset) on every `:focus-visible`, tabular figures on tables and times, the dialog backdrop, and turns off every transition and animation under `prefers-reduced-motion: reduce`. A short components layer styles native buttons and fields, with `primary`, `danger`, `icon` and `text` as the only button modifiers, so screens keep their markup and carry layout utilities only. Every other class string lives once, in the `ui/` component that owns the part.
- No source sets a `style` prop. Stage-graph geometry is SVG attributes. The overflow menu keeps placing itself with CSSOM writes in its toggle handler; the CSP governs `style` attributes and elements, not CSSOM.

**Typefaces and look**

- The look follows a reference prototype the project's owner supplied, worked through the frontend-design process and recorded in web-ui.md section 19: the reference's navy-and-fog palette as tokens (with `ok`, `bad`, `idle` and the signal tints moved one step for WCAG 2.2 AA, and a derived dark set), ruled rows instead of cards, heavy wide headings, and the run page's stage rail as the one bold element.
- Text is set in Archivo, from `@fontsource-variable/archivo/standard.css` (weight and width axes), and code, build numbers, SHAs and logs in JetBrains Mono, from `@fontsource-variable/jetbrains-mono/wght.css`. Both are OFL-1.1, both load from `/assets` as hashed woff2 files with `font-display: swap`, and the browser fetches only the subsets a page needs through each face's `unicode-range`. Archivo publishes latin, latin-ext and vietnamese only (TD-111). Nothing loads from a font service: the CSP allows `font-src 'self'` only.
- The smoke flow renders "1111" and "8888" in Archivo with tabular figures at 14px and fails when the widths differ, so a font upgrade that loses `tnum` is caught.
- `NOTICE` names `lucide-react` and both font packages with their licences, and carries the typefaces' copyright lines and the full OFL-1.1 text.
- The navigation is text-only, as in the reference; lucide icons appear on icon buttons, search fields and facts. The product mark is redrawn in house; the reference's product name is not used.

**Licence lint**

- A package passes when one side of its OR expression is MIT, ISC, Apache-2.0, BSD-2-Clause or BSD-3-Clause; or is OFL-1.1 and the name starts with `@fontsource-variable/`; or is the licence `npmBuildOnly` grants that name, and the lockfile entry has `"dev": true`.
- `npmBuildOnly` is a named list in the lint: `lightningcss` and `lightningcss-*` may carry MPL-2.0, and `tslib` may carry 0BSD. Both run only inside the build image and leave nothing in `web/dist`. MPL-2.0 is copyleft per file and binds only distribution of those files; 0BSD has no conditions at all. A shipped entry with either licence fails, and a new exception is always a reviewed edit of that list, never a licence allowed for every build-only package.
- The name is the last `node_modules/` segment, so nested and bundled copies match. The NOTICE rule for shipped packages is unchanged. `TestNPMLicenseProblems` gains cases for each exception, each exception shipped, MPL-2.0 under another name, OFL-1.1 outside the font scope, and another licence inside it.

**Browser flows**

- All 47 flows pass against the new markup and keep failing on a console error, a page error, a browser dialog or a visible Retry button, so a CSP refusal fails the run.
- The class reads move to attributes the markup owns: `.chain` to `getByTestId('audit-chain')`, `.guide-status` to `getByTestId('task-status')`, `.log-mark` to `[aria-current="true"]` on the opened log line, and `toHaveClass(/log-error/)` to `toHaveAttribute('data-kind', 'error')`. A `status` role was not used for the first two, because it would re-announce every poll beside the toast.
- Every screen has screenshots at 1280px and 360px in both themes through the existing `shot` helper; with the faces bundled, the Linux image renders what users see.

**Migration**

- The work starts after M15 is committed. Step 1 swaps the toolchain with the house stylesheets loaded in a `legacy` cascade layer below Tailwind's components and utilities, so every screen looks as before while the CSP, chunk and licence gates are proven. Later steps rebuild the primitives, the shell and the screens, each deleting the house rules it replaces, until the `legacy` layer and `style.css` are gone. Every step ends with the build, `make test` and its flows green.

**Shortcuts**

- TD-110: one JS chunk with no code splitting, until the entry chunk passes 300 KB gzipped or TD-99 is fixed.
- TD-111: latin and latin-ext font subsets only, until users need another script.

## Alternatives considered

| Alternative | Complexity | Why rejected |
|---|---|---|
| Keep esbuild and add the Tailwind CLI | Low | Two build steps and the house HTML templating stay; Tailwind's first-party integration is its Vite plugin, and the user asked for Vite. |
| Vite 7 with esbuild JSX | Low | The `esbuild` option is deprecated in Vite 8, and the plugin peer range already covers 8; pinning the old major buys a migration later. |
| `@vitejs/plugin-react` | Low | Fast Refresh needs a dev server the project does not run, and its Babel chain brings a CC-BY-4.0 package. |
| Rely on Oxc's default JSX runtime | Low | A default change would ship a blank app; one config line pins it. |
| Tailwind automatic source detection | Low | Without the repository's `.gitignore` in the container it scans `e2e/` and grows the stylesheet from flow text. |
| Tailwind's default palette beside the tokens | Low | Any screen could reach for a zinc grey; clearing it leaves the tokens as the only colours. |
| `dark:` variants per component | Medium | Every component would carry both themes; one variable set per theme keeps them in one place. |
| Radix primitives | Medium | Its modal scroll lock injects a `<style>` element, which the CSP refuses. |
| Headless UI or React Aria | Medium | They pass the CSP but would replace about 350 lines of dialog, menu, select and tab code the flows already prove. Kept as the upgrade path for a primitive the platform lacks. |
| shadcn/ui with a class-merging helper | Medium | Built on Radix, and its look is the generic default the design plan avoids. |
| TanStack Query, a router library | Medium | The house router and `usePoll` implement the documented refresh rules exactly in under 200 lines. |
| Vitest | Low | The unit tests are pure logic on `node:test`; the 47 browser flows cover components. |
| Anchor positioning for the overflow menu | Low | Raises the browser floor for a placement the CSSOM code already does inside the CSP. |
| Keep system fonts | Low | Windows and the test image render different faces, so screenshots never show what users see. |
| A self-hosted font copied into `src/` | Low | Hand-maintained files and subsets; the font package versions them and Vite hashes them. |
| Allow MPL-2.0 (or 0BSD) for every build-only package | Low | A new licence would enter with no review; a named list makes each one a lint edit. |
| Drop the wasm32 Tailwind package to avoid `tslib` | Low | npm `overrides` cannot remove an optional dependency from the lockfile. |
| Code splitting by screen | Medium | An old tab would ask for a hashed chunk the new binary no longer has (TD-99). |
| `data-testid` on every element | Low | Roles and labels stay the contract; test ids only where no role fits. |

## Consequences

**Positive**

- The same two faces render on every OS and in the screenshots, and build numbers, SHAs and agent names are set in a monospace face that separates I, l and 1, and 0 and O.
- Tokens live in one stylesheet, and screens carry layout utilities only; the house stylesheets go.
- The CSP, the embed, the serving rules and the Go code outside the lint do not change.
- Every build proves no inline script or style, one chunk and no inlined asset, in `scripts/web.sh` and in the server image alike.
- The licence rule for what users receive is unchanged apart from fonts, and every build-only exception is named in code.
- The flows no longer read classes, so utility classes are free to change.

**Negative**

- The build-only tree grows from one package to about eighty lockfile entries, most of them platform binaries, and the Playwright and server image builds install them.
- Two non-allowed licences sit in the build tree (MPL-2.0, 0BSD), and the bundle carries two OFL-1.1 fonts (Archivo and JetBrains Mono), so `NOTICE` carries a second full licence text.
- Vite 8 and Rolldown 1.x are young majors; exact pins and the built-output check are the guard.
- About 130 KB of font loads on the first visit (the latin files of both faces), the binary embeds every published subset, and Cyrillic, Greek and other scripts fall back to system faces in body text (TD-111).
- The overflow menu's CSSOM placement is the one geometry written from script.

## Revisit when

- The entry chunk passes 300 KB gzipped, or TD-99 is fixed: split by screen (TD-110).
- Users need a script outside latin and latin-ext: add subsets (TD-111).
- A primitive the platform lacks is needed, such as a virtualised combobox or a date picker: Headless UI.
- A build-only package needs another licence: add it to `npmBuildOnly` by name, or replace the package.
- A Vite or Tailwind major drops Node 24 or changes the JSX or output defaults: move the Node tag in `scripts/web.sh` and `deploy/server.Dockerfile` together, and keep `dist.test.mjs` green.
- The tabular-figures check fails on an upgrade of the Archivo package: pin the older version or pick another face with `tnum`.
