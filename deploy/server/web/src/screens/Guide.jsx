// SPDX-License-Identifier: Apache-2.0
//
// Guide (plan R49-R54, R58): the documentation and the task catalogue, read-only and outside any
// project. A page tree on the left lists the documentation sections, then the tasks by category; on
// a narrow screen it folds into the top of a page. /guide is the home: the documentation pages
// grouped by section, then every task grouped by category in README order. One search covers both
// and marks what it found, the pills narrow the list, and both live in the address
// (?q=&category=), so Back returns to the same list. /guide/{page} renders one page from the
// server's block tree (ADR 0022 "Guide"): each block becomes a React element and every string React
// text, so markup in a page shows as text and no HTML string is ever parsed (R54). A chart is an
// image the server drew ahead (scripts/charts.sh), because the CSP refuses the inline styles a chart
// drawn in the page needs. Beside the page "On this page" follows the reader, code and headings
// have a copy button, and the foot leads to the previous and the next page.
// Guide links are plain same-origin links, which the shell sends through navigate; a link to a
// heading on the page in view scrolls to it. The home also lists the imported plugin tasks, with an
// Import button for tasks.import (ADR 0029).
import { useEffect, useMemo, useRef, useState } from 'react';
import { BookOpen, ChevronRight } from 'lucide-react';
import { api } from '../lib/api.js';
import { byCategory, filterTasks, hits, neighbours, outline, plain } from '../lib/guide.js';
import { startUploads } from '../lib/uploads.js';
import { navigate, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { H2, Panel } from '../ui/Panel.jsx';
import { ROW, RULE, Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useFinished } from '../ui/UploadCard.jsx';

// The plugin task table stacks below 640px: the name on its own row, then the rest beside it.
const STACK = [
  'max-sm:[&_thead]:hidden max-sm:[&_tr]:grid max-sm:[&_tr]:grid-cols-[48px_minmax(0,1fr)] max-sm:[&_tr]:gap-x-3 max-sm:[&_tr]:gap-y-1',
  'max-sm:[&_tr]:border-b max-sm:[&_tr]:border-rule max-sm:[&_tr]:py-3',
  'max-sm:[&_td]:border-0 max-sm:[&_td]:px-0 max-sm:[&_td]:py-0 max-sm:[&_td:first-child]:col-span-full max-sm:[&_td:last-child]:col-start-2',
].join(' ');

// REGISTER lays out the plugin task table, which carries Kind and Version columns of its own.
const REGISTER = [
  '[&_table]:table-fixed [&_th:nth-child(1)]:w-[24%] [&_th:nth-child(2)]:w-[72px] [&_th:nth-child(4)]:w-[22%]',
  '[&_td:first-child]:[overflow-wrap:anywhere] [&_td:first-child_a]:font-semibold [&_td:nth-child(2)]:text-ink-2',
  STACK,
].join(' ');

// home is the Guide home as the user left it, with its search and category, which Back returns to.
let home = '/guide';

const pagePath = (page, anchor) => '/guide/' + encodeURIComponent(page) + (anchor ? '#' + encodeURIComponent(anchor) : '');


export default function Guide({ page, session }) {
  // The tree, the home and a page's foot all read the index, so it is fetched once here. The tree
  // stands beside the page once the content is 900px wide, so a task's inputs table keeps its room.
  const index = usePoll(() => api('/api/guide'));
  return (
    <div className="@container">
      <div className="grid gap-x-8 @min-[900px]:grid-cols-[220px_minmax(0,1fr)]">
        {index.data && (
          <nav aria-label="Guide pages" className="sticky top-[72px] hidden max-h-[calc(100dvh/var(--zoom)-96px)] self-start overflow-y-auto @min-[900px]:block">
            <Tree index={index.data} page={page} />
          </nav>
        )}
        <div className="min-w-0">{page ? <GuidePage page={page} index={index} /> : <GuideHome index={index} session={session} />}</div>
      </div>
    </div>
  );
}

// DOCS is the documentation's own pill, before the tasks' categories.
const DOCS = 'Documentation';

const LEAF =
  'block rounded-ctl px-2 py-1 text-ink-2 no-underline [overflow-wrap:anywhere] hover:bg-tint hover:text-ink aria-[current=page]:bg-tint aria-[current=page]:font-semibold aria-[current=page]:text-ink';
const BRANCH = 'mt-4 mb-1 px-2 text-xs font-semibold text-ink-3';

// Tree is the page tree: the home, each documentation section with its pages, then the tasks, one
// fold per category. The page in view is marked and its category open.
function Tree({ index, page }) {
  const task = index.tasks.find((t) => t.page === page);
  const leaf = (href, text, here) => (
    <a className={LEAF} href={href} aria-current={here ? 'page' : undefined}>
      {text}
    </a>
  );
  const box = useRef(null);
  useEffect(() => {
    // keep the mark in view when a page opens far down a long tree
    const nav = box.current?.closest('nav');
    const a = box.current?.querySelector('[aria-current]');
    if (nav && a && (a.offsetTop < nav.scrollTop || a.offsetTop > nav.scrollTop + nav.clientHeight)) nav.scrollTop = a.offsetTop - nav.clientHeight / 3;
  }, [page]);
  return (
    <div ref={box} className="text-sm">
      {leaf('/guide', 'Guide home', !page)}
      {index.sections.map((s) => (
        <div key={s.title}>
          <p className={BRANCH}>{s.title}</p>
          <ul aria-label={s.title}>
            {s.pages.map((p) => (
              <li key={p.page}>{leaf(pagePath(p.page), p.title, p.page === page)}</li>
            ))}
          </ul>
        </div>
      ))}
      <div>
        <p className={BRANCH}>Tasks</p>
        <ul aria-label="Tasks">
          {byCategory(index.tasks).map((g) => (
            <li key={g.category}>
              <details open={g.category === task?.category}>
                <summary className={`${LEAF} cursor-pointer`}>
                  {g.category} <span className="tabular-nums">{g.tasks.length}</span>
                </summary>
                <ul className="ml-2 border-l border-rule pl-1">
                  {g.tasks.map((t) => (
                    <li key={t.name}>{leaf(pagePath(t.page), t.name, t.page === page)}</li>
                  ))}
                </ul>
              </details>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

// a card that is one link: a reference on the home, the previous and the next page at a page's foot
const CARD = 'flex min-w-0 items-center gap-2.5 rounded-panel border border-rule bg-panel px-4 py-3 text-ink no-underline shadow-card hover:border-live hover:text-live';

// Marked is text with what the search found marked.
function Marked({ text, q }) {
  return hits(text, q).map((h, i) => (h.hit ? <mark key={i} className="rounded-[3px] bg-warn-tint text-inherit">{h.text}</mark> : h.text));
}

function GuideHome({ index, session }) {
  const asked = new URLSearchParams(location.search);
  const [text, setText] = useState(asked.get('q') ?? '');
  const [category, setCategory] = useState(asked.get('category') ?? '');
  const box = useRef(null);
  useEffect(() => {
    const p = new URLSearchParams();
    if (text.trim()) p.set('q', text.trim());
    if (category) p.set('category', category);
    const search = p.size ? `?${p}` : '';
    home = '/guide' + search;
    if (search !== location.search) history.replaceState(null, '', location.pathname + search);
  }, [text, category]);
  useEffect(() => {
    // "/" goes to the search, unless the user is typing or a dialog is open
    const slash = (e) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || e.target.closest?.('input, textarea, select, [contenteditable], dialog')) return;
      e.preventDefault();
      box.current?.querySelector('input').focus();
    };
    addEventListener('keydown', slash);
    return () => removeEventListener('keydown', slash);
  }, []);
  const clear = () => {
    setText('');
    setCategory('');
  };
  return (
    <>
      <PageHeader title="Guide" description="How to install, run and use this server, the references for writing a pipeline, and every task a pipeline step can call." />
      <Panel plain poll={index}>
        {(d) => {
          const docs = d.sections.flatMap((s) => s.pages);
          if (!d.tasks.length && !docs.length) return <Empty>No pages in this build.</Empty>;
          const q = text.trim().toLowerCase();
          const found = filterTasks(d.tasks, { text });
          const shown = category === DOCS ? [] : filterTasks(found, { category });
          const sectionsFound = d.sections.map((s) => ({ ...s, pages: s.pages.filter((p) => p.title.toLowerCase().includes(q)) })).filter((s) => s.pages.length);
          const docsFound = sectionsFound.flatMap((s) => s.pages);
          const sections = !category || category === DOCS ? sectionsFound : [];
          const docsShown = sections.flatMap((s) => s.pages);
          const n = (c) => found.filter((t) => t.category === c).length;
          const pill = (id, label, count) => ({ id, label: <>{label} <span className="ml-1 text-xs font-normal tabular-nums">{count}</span></> });
          const open = (e) => {
            e.preventDefault();
            const first = docsShown[0] ?? shown[0]; // as the page lists them
            if (q && first) navigate(pagePath(first.page));
          };
          return (
            <>
              <form ref={box} role="search" onSubmit={open}>
                <Toolbar searchLabel="Search the Guide" search={text} onSearch={setText} count={`${docsShown.length + shown.length} of ${docs.length + d.tasks.length} pages`}>
                  <span className="text-sm text-ink-2 max-sm:hidden">
                    <kbd className="rounded-chip border border-edge px-1 font-mono text-xs">/</kbd> to search, <kbd className="rounded-chip border border-edge px-1 font-mono text-xs">Enter</kbd> opens the first result
                  </span>
                </Toolbar>
              </form>
              <Tabs label="Category" tabs={[pill('', 'All', docsFound.length + found.length), pill(DOCS, DOCS, docsFound.length), ...byCategory(d.tasks).map((g) => pill(g.category, g.category, n(g.category)))]} value={category} onChange={setCategory} />
              {sections.map((s) => (
                // an id holds no space, which aria-labelledby would read as two ids
                <section key={s.title} className="mb-[34px]" aria-labelledby={`guide-doc-${s.title.replaceAll(' ', '-')}`}>
                  <h2 id={`guide-doc-${s.title.replaceAll(' ', '-')}`} className={`${H2} mb-2.5`}>
                    {s.title}
                    <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums">{s.pages.length}</span>
                  </h2>
                  <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(230px,100%),1fr))] gap-3">
                    {s.pages.map((r) => (
                      <li key={r.page} className="min-w-0">
                        <a className={`${CARD} h-full font-semibold`} href={pagePath(r.page)}>
                          <BookOpen size={16} strokeWidth={1.5} aria-hidden="true" className="shrink-0 text-ink-2" />
                          <span className="min-w-0">
                            <Marked text={r.title} q={q} />
                          </span>
                        </a>
                      </li>
                    ))}
                  </ul>
                </section>
              ))}
              {!q && !category && session?.can('tasks.view') && <PluginTasks mayImport={session.can('tasks.import')} />}
              {shown.length === 0 && docsShown.length === 0 ? (
                <div className={RULE}>
                  <Empty
                    action={
                      <button type="button" onClick={clear}>
                        Clear search
                      </button>
                    }
                  >
                    Nothing in the Guide matches this search.
                  </Empty>
                </div>
              ) : (
                byCategory(shown).map((g, i) => (
                  <section key={g.category} className={i ? 'mt-[34px]' : undefined} aria-labelledby={`guide-${g.category}`}>
                    <h2 id={`guide-${g.category}`} className={`${H2} mb-2.5`}>
                      {g.category}
                      <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums">{g.tasks.length}</span>
                    </h2>
                    <ul className={RULE} aria-label={`${g.category} tasks`}>
                      {g.tasks.map((t) => (
                        // the name's link covers the row, so a click anywhere on it opens the task
                        <li key={t.name} className={`${ROW} group relative grid grid-cols-[minmax(0,1fr)_16px] items-center gap-x-4 gap-y-1 last:border-b-0 sm:grid-cols-[minmax(0,28%)_minmax(0,1fr)_16px]`}>
                          <a className="font-semibold [overflow-wrap:anywhere] after:absolute after:inset-0" href={pagePath(t.page)}>
                            <Marked text={t.name} q={q} />
                          </a>
                          <span className="max-sm:col-start-1 max-sm:row-start-2">
                            <Marked text={t.purpose} q={q} />
                          </span>
                          <ChevronRight size={16} strokeWidth={1.5} aria-hidden="true" className="text-ink-2 opacity-0 group-hover:opacity-100 max-sm:col-start-2 max-sm:row-start-1 max-sm:opacity-100" />
                        </li>
                      ))}
                    </ul>
                  </section>
                ))
              )}
            </>
          );
        }}
      </Panel>
    </>
  );
}

// PluginTasks lists the imported plugin tasks, the highest version of each major, from
// GET /api/tasks; mayImport adds the Import task button.
// shortcut: a plugin task has no Guide page with its inputs, render one from the stored manifest when plugin tasks are in wide use (TD-220)
function PluginTasks({ mayImport }) {
  const list = usePoll(() => api('/api/tasks'));
  const [importing, setImporting] = useState(false);
  useFinished('task', list.reload);
  const plugins = (list.data?.items ?? []).filter((t) => t.plugin);
  if (!plugins.length && !mayImport) return null;
  return (
    <section className="mb-[34px]" aria-labelledby="guide-plugins">
      <div className="mb-2.5 flex items-center justify-between gap-3">
        <h2 id="guide-plugins" className={H2}>
          Plugin tasks
          <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums">{plugins.length}</span>
        </h2>
        {mayImport && (
          <button type="button" onClick={() => setImporting(true)}>
            Import task
          </button>
        )}
      </div>
      {plugins.length === 0 ? (
        <div className={RULE}>
          <Empty>No plugin task is imported. Import a bundle zip with task.yaml at its root.</Empty>
        </div>
      ) : (
        <div className={`${REGISTER} ${RULE}`}>
          <Table label="Plugin tasks" head={['Task', 'Kind', 'Purpose', 'Version']}>
            {plugins.map((t) => (
              <tr key={`${t.name}@${t.version}`}>
                <td>
                  <span className="font-semibold">{`${t.name}@${t.version.split('.')[0]}`}</span>
                  <span className="block text-sm text-ink-2">{t.friendlyName}</span>
                </td>
                <td>
                  <Chip lamp="unknown">Plugin</Chip>
                </td>
                <td>{t.description}</td>
                <td className="tabular-nums">{t.version}</td>
              </tr>
            ))}
          </Table>
        </div>
      )}
      {importing && <ImportTask onClose={() => setImporting(false)} />}
    </section>
  );
}

// ImportTask hands the bundle zip to the upload card in the corner (lib/uploads.js) and closes.
function ImportTask({ onClose }) {
  const [file, setFile] = useState(null);
  const submit = () => {
    startUploads([{ kind: 'task', name: file.name, size: file.size, url: '/api/tasks/import', type: 'application/zip', file }]);
    onClose();
  };
  return (
    <Dialog title="Import task" onClose={onClose} onSubmit={submit} submitLabel="Import task">
      <Field label="Bundle" hint="A zip with task.yaml at its root, at most 100 MiB. A version imported once cannot be imported again.">
        <input type="file" accept=".zip,application/zip" required onChange={(e) => setFile(e.target.files[0] ?? null)} />
      </Field>
    </Dialog>
  );
}

// jump scrolls to the heading an anchor names and moves focus there, for keyboard and screen
// reader users.
function jump(anchor) {
  const el = document.getElementById(anchor);
  el?.scrollIntoView();
  el?.focus({ preventScroll: true });
}

// useReading is the id of the heading the reader is at: the last of ids above the top of the view.
// At the end of the page that is the one the address names, or the last, since the headings there
// cannot reach the top.
function useReading(ids) {
  const [at, setAt] = useState('');
  useEffect(() => {
    const read = () => {
      const top = (id) => document.getElementById(id)?.getBoundingClientRect().top ?? Infinity;
      let now = ids.findLast((id) => top(id) < 120) ?? ids[0] ?? '';
      if (scrollY > 0 && innerHeight + scrollY >= document.documentElement.scrollHeight - 2) {
        const asked = ids.find((id) => '#' + encodeURIComponent(id) === location.hash);
        now = asked && top(asked) >= 0 && top(asked) < innerHeight ? asked : (ids.at(-1) ?? '');
      }
      setAt(now);
    };
    read();
    addEventListener('scroll', read, { passive: true });
    addEventListener('resize', read);
    return () => {
      removeEventListener('scroll', read);
      removeEventListener('resize', read);
    };
  }, [ids]);
  return at;
}

const ENTRY =
  'block border-l-2 border-transparent py-1 pl-3 text-sm text-ink-2 no-underline [overflow-wrap:anywhere] hover:text-ink aria-[current=location]:border-accent aria-[current=location]:font-semibold aria-[current=location]:text-ink';

// Outline lists the page's headings and marks the one in view; a section's own headings show while
// the reader is in it, or always with all.
function Outline({ page, items, at, all = false }) {
  const link = (h, cls = '') => (
    <a className={`${ENTRY} ${cls}`} href={pagePath(page, h.id)} aria-current={h.id === at ? 'location' : undefined} onClick={inPage}>
      {h.text}
    </a>
  );
  return (
    <ul>
      {items.map((h) => (
        <li key={h.id}>
          {link(h)}
          {h.subs.length > 0 && (all || h.id === at || h.subs.some((x) => x.id === at)) && (
            <ul>
              {h.subs.map((x) => (
                <li key={x.id}>{link(x, 'pl-6')}</li>
              ))}
            </ul>
          )}
        </li>
      ))}
    </ul>
  );
}

// OnThisPage is the outline beside the page, which scrolls on its own to keep the mark in view.
function OnThisPage({ page, items }) {
  const ids = useMemo(() => items.flatMap((h) => [h.id, ...h.subs.map((x) => x.id)]), [items]);
  const at = useReading(ids);
  const box = useRef(null);
  useEffect(() => {
    const el = box.current;
    const a = el.querySelector('[aria-current]');
    if (!a) return;
    if (a.offsetTop < el.scrollTop || a.offsetTop + a.offsetHeight > el.scrollTop + el.clientHeight) el.scrollTop = a.offsetTop - el.clientHeight / 2;
  }, [at]);
  return (
    <nav ref={box} aria-label="On this page" className="sticky top-[72px] max-h-[calc(100dvh/var(--zoom)-96px)] hidden self-start overflow-y-auto @min-[1040px]:block">
      <p className="mb-1.5 pl-3 text-sm font-semibold">On this page</p>
      <Outline page={page} items={items} at={at} />
    </nav>
  );
}

// Neighbours leads to the page before and after this one, in its category or in the page tree.
function Neighbours({ index, page }) {
  const [prev, next] = neighbours(index, page);
  const card = (x, label, cls) => (
    <a className={`${CARD} ${cls}`} href={pagePath(x.page)}>
      <span className="min-w-0">
        <span className="block text-xs text-ink-2">{label}</span>
        <span className="font-semibold [overflow-wrap:anywhere]">{x.name ?? x.title}</span>
      </span>
    </a>
  );
  if (!prev && !next) return null;
  return (
    <nav aria-label="Previous and next page" className="mt-4 grid gap-3 sm:grid-cols-2">
      {prev && card(prev, 'Previous', '')}
      {next && card(next, 'Next', 'sm:col-start-2 sm:justify-end sm:text-right')}
    </nav>
  );
}

function GuidePage({ page, index }) {
  const doc = usePoll(() => api('/api/guide/' + encodeURIComponent(page)), null, [page]);
  // The index gives a task page its category and a documentation page its section.
  const task = index.data?.tasks.find((t) => t.page === page);
  const section = index.data?.sections.find((s) => s.pages.some((p) => p.page === page));
  const items = useMemo(() => outline(doc.data?.blocks), [doc.data]);
  const long = items.length > 1;

  // A link from another page to a heading here lands once the page has loaded. A malformed
  // percent-escape in the fragment would throw a URIError; ignore it rather than crash the app,
  // which has no error boundary (F28).
  useEffect(() => {
    if (!doc.data || !location.hash) return;
    let target;
    try {
      target = decodeURIComponent(location.hash.slice(1));
    } catch {
      return;
    }
    jump(target);
  }, [doc.data]);

  return (
    <>
      <PageHeader
        back={
          <button type="button" className="icon mt-1 shrink-0" aria-label="Back to the Guide" onClick={() => navigate(home)}>
            <Glyph name="back" size={20} />
          </button>
        }
        title={doc.data?.title ?? 'Guide'}
        description={
          <>
            <a className="font-semibold" href="/guide">
              Guide
            </a>
            {task && (
              <>
                {', '}
                <a href={`/guide?category=${encodeURIComponent(task.category)}`}>{task.category}</a> task
              </>
            )}
            {section && `, ${section.title}`}
          </>
        }
      />
      {/* the content's own width decides, not the window's, so the Text size zoom and a folded sidebar
          count; below 1040px the outline would cut off a task's inputs table */}
      <div className="@container">
        <div className={long ? 'grid gap-x-6 @min-[1040px]:grid-cols-[minmax(0,1fr)_200px]' : undefined}>
          <div className="min-w-0">
            {index.data && (
              // the narrow screen's page tree; like the outline it closes when a link in it is followed
              <details className={`${RULE} mb-3.5 @min-[900px]:hidden`} onClickCapture={(e) => e.target.closest('a') && (e.currentTarget.open = false)}>
                <summary className="cursor-pointer font-semibold">Guide pages</summary>
                <div className="mt-2">
                  <Tree index={index.data} page={page} />
                </div>
              </details>
            )}
            {long && (
              // the narrow screen's outline; it closes before the link scrolls, so the target does not move
              <details className={`${RULE} mb-3.5 @min-[1040px]:hidden`} onClickCapture={(e) => e.target.closest('a') && (e.currentTarget.open = false)}>
                <summary className="cursor-pointer font-semibold">On this page</summary>
                <div className="mt-2">
                  <Outline page={page} items={items} all />
                </div>
              </details>
            )}
            <Panel poll={doc}>
              {(d) => (
                // a long name in the text breaks rather than widen a phone's page; table cells keep their own rule
                <article className="[overflow-wrap:anywhere]">
                  <Blocks blocks={d.blocks} />
                </article>
              )}
            </Panel>
            {doc.data && index.data && <Neighbours index={index.data} page={page} />}
          </div>
          {long && <OnThisPage key={page} page={page} items={items} />}
        </div>
      </div>
    </>
  );
}

// Blocks renders a block list; a table takes the text of the heading above it as its name.
function Blocks({ blocks = [] }) {
  let heading = '';
  return blocks.map((b, i) => {
    if (b.type === 'heading') heading = plain(b.inlines);
    return <Block key={i} block={b} label={heading} />;
  });
}

// Each block keeps its own space above it, except the first in its list or list item; prose keeps
// a readable measure, and headings take the wide face of the screen's own headings.
const FLOW = 'mt-3 first:mt-0';
const MINOR = 'scroll-mt-16 text-[15px] font-bold focus:outline-none';
const HEADING = {
  h2: `scroll-mt-16 ${H2} focus:outline-none`,
  h3: MINOR,
  h4: MINOR,
  h5: MINOR,
  h6: MINOR,
};

function Block({ block: b, label }) {
  switch (b.type) {
    case 'heading': {
      // The page title is the screen's h1, so the page's own headings start at h2.
      const H = `h${Math.min(Math.max(b.level ?? 2, 2), 6)}`;
      return (
        <div className={`group flex items-center gap-1.5 first:mt-0 ${H === 'h2' ? 'mt-8' : 'mt-6'}`}>
          <H id={b.id} tabIndex={b.id ? -1 : undefined} className={`min-w-0 ${HEADING[H]}`}>
            <Inlines list={b.inlines} />
          </H>
          {b.id && (
            <span className="-my-1.5 opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-sm:hidden">
              <CopyButton row label={`Copy link to ${plain(b.inlines)}`} text={`${location.origin}${location.pathname}#${encodeURIComponent(b.id)}`} />
            </span>
          )}
        </div>
      );
    }
    case 'paragraph':
      return (
        <p className={`${FLOW} max-w-[72ch]`}>
          <Inlines list={b.inlines} />
        </p>
      );
    case 'quote':
      return (
        <blockquote className={`${FLOW} mx-0 max-w-[72ch] border-l-[3px] border-rule pl-2.5 text-ink-2`}>
          <Blocks blocks={b.blocks} />
        </blockquote>
      );
    case 'list': {
      const L = b.ordered ? 'ol' : 'ul';
      return (
        <L className={`${FLOW} pl-5 ${b.ordered ? 'list-decimal' : 'list-disc'}`}>
          {(b.items ?? []).map((item, i) => (
            <li key={i} className="max-w-[72ch] [&+&]:mt-1">
              <Blocks blocks={item} />
            </li>
          ))}
        </L>
      );
    }
    case 'table': {
      const right = (i) => b.align?.[i] === 'right';
      return (
        <div className={FLOW}>
          {/* a table in a page grows with it: a scroll box of its own would stop the reader at every long one */}
          <Table scroll={false} label={label || 'Table'} head={(b.header ?? []).map((h, i) => ({ label: <Inlines list={h} />, num: right(i) }))}>
            {(b.rows ?? []).map((r, i) => (
              <tr key={i}>
                {r.map((cell, j) => (
                  <td key={j} className={right(j) ? 'num' : '[overflow-wrap:break-word]'}>
                    <Inlines list={cell} />
                  </td>
                ))}
              </tr>
            ))}
          </Table>
        </div>
      );
    }
    case 'code':
      return (
        <div className={`${FLOW} relative`}>
          {/* Focusable so a keyboard can scroll a wide example sideways. */}
          <pre tabIndex={0} className="min-h-12 overflow-x-auto rounded-ctl bg-log py-3 pr-14 pl-3.5 leading-relaxed text-log-ink">
            <code>{b.text ?? ''}</code>
          </pre>
          <span className="absolute top-2 right-2 rounded-ctl bg-panel">
            <CopyButton row label="Copy code" text={b.text ?? ''} />
          </span>
        </div>
      );
    case 'chart':
      return <Chart block={b} />;
    default:
      return null;
  }
}

// Chart shows a drawn chart in the theme in view, scaled to the page, with a link to it at full
// size and its source. A chart that does not load (not drawn in this build) shows its source.
function Chart({ block: b }) {
  const [broken, setBroken] = useState(false);
  const src = (theme) => `/api/guide/charts/${b.chart}-${theme}.svg`;
  const alt = b.title ? `Chart: ${b.title}` : 'Chart';
  const source = (
    <pre tabIndex={0} className="mt-2 overflow-x-auto rounded-ctl bg-log py-3 pl-3.5 leading-relaxed text-log-ink">
      <code>{b.text ?? ''}</code>
    </pre>
  );
  if (broken) {
    return (
      <div className={FLOW}>
        <p className="text-sm text-ink-2">This chart is not drawn in this build. Its source:</p>
        {source}
      </div>
    );
  }
  return (
    <figure className={`${FLOW} mx-0`}>
      {/* Focusable so a keyboard can scroll a chart that is still wide at its smallest. */}
      <div tabIndex={0} className="overflow-x-auto rounded-panel border border-rule bg-panel p-3">
        {['light', 'dark'].map((t) => (
          <img key={t} className={`chart-${t} h-auto max-w-full`} src={src(t)} alt={alt} loading="lazy" onError={() => setBroken(true)} />
        ))}
      </div>
      <figcaption className="mt-1.5 text-sm text-ink-2">
        {['light', 'dark'].map((t) => (
          <a key={t} className={`chart-${t}`} href={src(t)} target="_blank" rel="noopener">
            Open the chart at full size
          </a>
        ))}
        <details className="mt-1">
          <summary className="cursor-pointer">Chart source</summary>
          {source}
        </details>
      </figcaption>
    </figure>
  );
}

function Inlines({ list = [] }) {
  return list.map((n, i) => <Inline key={i} node={n} />);
}

function Inline({ node: n }) {
  switch (n.type) {
    case 'text':
      return n.text ?? '';
    case 'code':
      return <code className="rounded-chip bg-tint px-1 text-[13px]">{n.text ?? ''}</code>;
    case 'em':
      return (
        <em>
          <Inlines list={n.children} />
        </em>
      );
    case 'strong':
      return (
        <strong>
          <Inlines list={n.children} />
        </strong>
      );
    case 'link':
      return (
        <a href={pagePath(n.page, n.anchor)} onClick={inPage}>
          <Inlines list={n.children} />
        </a>
      );
    case 'anchor':
      // a link target in the text (<a id> in the page); jump focuses it
      return <span id={n.anchor} tabIndex={-1} className="scroll-mt-16 focus:outline-none" />;
    default:
      return null;
  }
}

// inPage scrolls to a heading of the page in view instead of navigating; a link to another page
// is left to the shell, which navigates inside the SPA.
function inPage(e) {
  const a = e.currentTarget;
  if (a.pathname !== location.pathname || !a.hash || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  history.pushState(null, '', a.hash);
  jump(decodeURIComponent(a.hash.slice(1)));
}
