/* Unpacks the saved canvas export into two things:

     boards/   one finished page per artboard, opens from disk, nothing to serve
     project/  the artboards' real sources (.dc.html), the canvas runtime that
               renders them, theme.css and the fonts, all offline

   The export is a single HTML holding every board gzipped in a
   __bundler/manifest, and each of those boards is itself a bundle carrying its
   own source in __bundler/template plus its resources in its own manifest.

   usage: node extract.js "Minzo Dev Dashboard Redesign.html" */
const fs = require('fs');
const path = require('path');
const zlib = require('zlib');

const source = process.argv[2] || 'Minzo Dev Dashboard Redesign.html';
const here = __dirname;
const boardsDir = path.join(here, 'boards');
const projectDir = path.join(here, 'project');

/* Canvas titles to the file names the sources had, so dc-import keeps resolving
   and a reader can still find a screen by name. */
const NAMES = {
  'overview': 'Main',
  'ibe-web dashboard': 'Project',
  'sidebar': 'Side',
  'top bar': 'Top',
  'ring-o colour options': 'RingOptions',
  'pipelines': 'Pipelines',
  'pipeline web-deploy': 'Pipeline',
  'run web-deploy 2041': 'Run',
  'environment production': 'Environment',
  'approvals': 'Approvals',
  'new pipeline': 'NewPipeline',
  'pools and agents': 'Agents',
  'tokens': 'Tokens',
  'audit log': 'Audit',
  'edit, extend and rotate a token': 'TokenEdit',
  'roles': 'Roles',
  'sign in': 'SignIn',
  'users': 'Users',
  'sign-in settings': 'AdminSignIn',
  'sign-in policy': 'SignInPolicy',
  'two-step sign-in': 'TwoStep',
  'set up two-step sign-in': 'MfaSetup',
  'sign in with a provider': 'SsoSignIn',
  'agent versions': 'AgentVersions',
  'upload an agent version': 'AgentUpload',
  'update or roll back an agent': 'AgentUpdate'
};

function blockIn(text, type) {
  const open = text.indexOf(`<script type="__bundler/${type}">`);
  if (open < 0) return null;
  const from = text.indexOf('>', open) + 1;
  return text.slice(from, text.indexOf('</script>', from));
}

function bytesOf(entry) {
  const raw = Buffer.from(entry.data, 'base64');
  return entry.compressed ? zlib.gunzipSync(raw) : raw;
}

function slug(label) {
  return label.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 48);
}

const src = fs.readFileSync(path.join(here, source), 'utf8');
const outer = JSON.parse(blockIn(src, 'manifest'));
const order = JSON.parse(blockIn(src, 'page_order'));
const docTitle = (/<title>([^<]+)<\/title>/.exec(
  JSON.parse(blockIn(src, 'template')).replace(/\\u002F/g, '/')) || [, source])[1];
const product = docTitle.replace(/\s+Dashboard Redesign$/i, '');

fs.rmSync(boardsDir, { recursive: true, force: true });
fs.rmSync(projectDir, { recursive: true, force: true });
fs.mkdirSync(boardsDir, { recursive: true });
fs.mkdirSync(path.join(projectDir, 'fonts'), { recursive: true });
fs.mkdirSync(path.join(projectDir, 'vendor'), { recursive: true });

const written = new Set();
function put(rel, data) {
  if (written.has(rel)) return rel;
  fs.writeFileSync(path.join(projectDir, rel), data);
  written.add(rel);
  return rel;
}

const pages = [];
let themeCss = null;

order.forEach((id, i) => {
  const page = outer[id];
  if (!page) { console.log(`  ${id} is missing from the manifest`); return; }

  const html = bytesOf(page).toString('utf8');
  const title = (/<title>([^<]*)<\/title>/i.exec(html) || [, `Board ${i + 1}`])[1].trim();
  const short = title.replace(new RegExp('^' + product + '\\s+', 'i'), '').trim();
  const name = NAMES[short.toLowerCase()] || short.replace(/[^A-Za-z0-9]+/g, '');
  const snapshot = `${String(i + 1).padStart(2, '0')}-${slug(short)}.html`;
  fs.writeFileSync(path.join(boardsDir, snapshot), html);

  const inner = JSON.parse(blockIn(html, 'manifest') || '{}');
  const ext = JSON.parse(blockIn(html, 'ext_resources') || '[]');
  const template = JSON.parse(blockIn(html, 'template') || '""');
  const named = {};
  ext.forEach(e => { named[e.uuid] = e.id; });

  /* Every resource this board pulled in, under the name the source asked for. */
  const localOf = {};
  Object.keys(inner).forEach(uuid => {
    const entry = inner[uuid];
    const asked = named[uuid];
    const data = bytesOf(entry);

    if (asked && /\.dc\.html$/.test(asked)) {
      localOf[uuid] = put(path.basename(asked), data);
      return;
    }
    if (asked && asked.indexOf('fonts.googleapis.com') >= 0) {
      const css = data.toString('utf8').replace(/url\("([0-9a-f-]{36})"\)/g, (_, u) => `url("fonts/${u}.woff2")`);
      localOf[uuid] = put('fonts.css', css);
      return;
    }
    if (asked && /^https?:/.test(asked)) {
      localOf[uuid] = put('vendor/' + path.basename(new URL(asked).pathname), data);
      return;
    }
    if (entry.mime === 'font/woff2') { put(`fonts/${uuid}.woff2`, data); return; }
    if (entry.mime === 'text/javascript') { localOf[uuid] = put('support.js', data); return; }
    if (entry.mime === 'text/css') { localOf[uuid] = put(`${name}.css`, data); return; }
  });

  /* The template carries uuids where the source carried paths; put them back. */
  let restored = template;
  Object.keys(localOf).forEach(uuid => {
    restored = restored.split(uuid).join(localOf[uuid]);
  });
  Object.keys(named).forEach(uuid => {
    if (!localOf[uuid]) restored = restored.split(uuid).join(named[uuid]);
  });
  /* The font CSS is inlined into the template as well, still pointing at the
     bundle's own ids, so point those at the font files written beside it. */
  restored = restored.replace(/url\("([0-9a-f-]{36})"\)/g, (_, u) => `url("fonts/${u}.woff2")`);

  if (!themeCss) {
    const style = /<style>(\/\*[^]*?\.ah\.light[^]*?)<\/style>/.exec(restored);
    if (style) themeCss = style[1];
  }

  fs.writeFileSync(path.join(projectDir, `${name}.dc.html`), restored);
  pages.push({ snapshot, name, label: short, bytes: html.length, source: restored.length });
  console.log(`  ${snapshot.padEnd(44)} ${(name + '.dc.html').padEnd(22)} ${short}`);
});

if (themeCss) put('theme.css', themeCss);

const cards = pages.map(p =>
  `    <div class="card"><b>${p.label}</b><code>${p.name}.dc.html</code>` +
  `<span><a href="boards/${p.snapshot}">Snapshot</a>` +
  `<a href="project/${p.name}.dc.html">Source</a></span></div>`).join('\n');

fs.writeFileSync(path.join(here, 'index.html'), `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${docTitle}</title>
<style>
:root { --bg:#f3f5f9; --surface:#fff; --line:#e0e5ee; --ink:#0e1626; --ink-2:#566073; --acc:#2f5bd7; color-scheme:light }
@media (prefers-color-scheme:dark){:root:not([data-theme="light"]){
  --bg:#0a0e16; --surface:#121a28; --line:#222c3d; --ink:#eef2f8; --ink-2:#95a1b4; --acc:#7fa0ff; color-scheme:dark }}
:root[data-theme="dark"]{
  --bg:#0a0e16; --surface:#121a28; --line:#222c3d; --ink:#eef2f8; --ink-2:#95a1b4; --acc:#7fa0ff; color-scheme:dark }
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font:15px/1.55 system-ui,-apple-system,"Segoe UI",sans-serif}
.wrap{max-width:1040px;margin:0 auto;padding-block:36px 60px;
  padding-left:max(16px,env(safe-area-inset-left,0px));padding-right:max(16px,env(safe-area-inset-right,0px))}
h1{margin:0;font-size:30px;line-height:1.15;font-weight:700;letter-spacing:-.025em}
p{margin:8px 0 0;color:var(--ink-2);max-width:76ch}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(250px,1fr));gap:12px;margin-top:24px}
.card{background:var(--surface);border:1px solid var(--line);border-radius:13px;padding:14px 15px;
  display:flex;flex-direction:column;gap:5px;min-width:0}
.card b{font-weight:600}
.card code{font-family:ui-monospace,Consolas,monospace;font-size:12px;color:var(--ink-2);
  overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.card span{display:flex;gap:10px;margin-top:3px}
.card a{font-size:13px;font-weight:600;color:var(--acc);text-decoration:none}
.card a:hover{text-decoration:underline}
</style>
</head>
<body>
<div class="wrap">
  <h1>${docTitle}</h1>
  <p><b>Snapshot</b> is the board as the canvas rendered it: one finished page, its own styles and
  fonts inside it, opens from disk. <b>Source</b> is the artboard itself, the one with the loops and
  the data still in it, rendered here by the canvas's own runtime — that one needs the folder served
  over HTTP, because the runtime fetches the sidebar and the top bar beside it.</p>
  <div class="grid">
${cards}
  </div>
</div>
</body>
</html>
`);

console.log(`\n${pages.length} boards into boards/, ${written.size} files into project/`);
console.log(`index.html rewritten for "${docTitle}"`);
