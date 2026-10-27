// SPDX-License-Identifier: Apache-2.0
//
// Builds the SPA into dist/: index.html, one hashed script, one hashed stylesheet and the font
// files under dist/assets, which web/embed.go serves as immutable. Run through scripts/web.sh build,
// never with host Node (ADR 0024). Nothing is inlined, so the strict CSP in web/embed.go holds.
import { defineConfig } from 'vite';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  publicDir: false,
  plugins: [tailwindcss()],
  // JSX through Vite's own transform, pinned so a default change cannot ship a blank app.
  oxc: { jsx: { runtime: 'automatic', importSource: 'react' } },
  // shortcut: one JS chunk with no code splitting, split by screen once the entry chunk passes
  // 300 KB gzipped or TD-99 is fixed (TD-110).
  build: {
    outDir: 'dist',
    assetsInlineLimit: 0,
    cssCodeSplit: false,
    modulePreload: { polyfill: false },
  },
});
