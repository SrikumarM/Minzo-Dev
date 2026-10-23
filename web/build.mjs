// SPDX-License-Identifier: Apache-2.0
//
// Builds the SPA into dist/: one hashed script and stylesheet under dist/assets, and
// dist/index.html naming them. Run through scripts/web.sh build, never with host Node.
import * as esbuild from 'esbuild';
import { readFileSync, writeFileSync } from 'node:fs';

const result = await esbuild.build({
  entryPoints: ['src/main.jsx'],
  bundle: true,
  minify: true,
  format: 'esm',
  jsx: 'automatic',
  legalComments: 'none', // licence texts live in NOTICE
  entryNames: '[name]-[hash]',
  outdir: 'dist/assets',
  metafile: true,
});

const [js, out] = Object.entries(result.metafile.outputs).find(([, o]) => o.entryPoint === 'src/main.jsx');
const url = (file) => file.replace(/^dist/, ''); // root-relative, so deep links such as /runs/7 load them
writeFileSync('dist/index.html', readFileSync('index.html', 'utf8')
  .replace('%CSS%', url(out.cssBundle))
  .replace('%JS%', url(js)));
