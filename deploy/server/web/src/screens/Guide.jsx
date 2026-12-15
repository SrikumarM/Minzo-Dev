// SPDX-License-Identifier: Apache-2.0
//
// Guide (plan R49-R54, R58): the task catalogue and the authoring references, read-only and outside
// any project. /guide is the home: every task grouped by category in README order, then the
// references as a category of their own, Writing pipelines. One search covers both and marks what it
// found, the category pills narrow the list, and both live in the address (?q=&category=), so Back
// returns to the same list. /guide/{page} renders
// one page from the server's block tree (ADR 0022 "Guide"): each block becomes a React element and
// every string React text, so markup in a page shows as text and no HTML string is ever parsed (R54).
// Beside it "On this page" follows the reader, code and headings have a copy button, and the foot
// leads to the previous and the next page.
// Guide links are plain same-origin links, which the shell sends through navigate; a link to a
// heading on the page in view scrolls to it. The home also lists the imported plugin tasks, with an
// Import button for tasks.import (ADR 0029).
import { useEffect, useMemo, useRef, useState } from 'react';
import { BookOpen, ChevronRight } from 'lucide-react';
import { ApiError, api } from '../lib/api.js';
import { byCategory, filterTasks, hits, neighbours, outline, plain } from '../lib/guide.js';
import { navigate, useAction, usePoll } from '../hooks.js';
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
import { useToast } from '../ui/Toast.jsx';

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
  return page ? <GuidePage page={page} /> : <GuideHome session={session} />;
}

// WRITING is the references' own category, after the tasks' ones.
const WRITING = 'Writing pipelines';

// a card that is one link: a reference on the home, the previous and the next page at a page's foot
const CARD = 'flex min-w-0 items-center gap-2.5 rounded-panel border border-rule bg-panel px-4 py-3 text-ink no-underline shadow-card hover:border-live hover:text-live';

// Marked is text with what the search found marked.
function Marked({ text, q }) {
  return hits(text, q).map((h, i) => (h.hit ? <mark key={i} className="rounded-[3px] bg-warn-tint text-inherit">{h.text}</mark> : h.text));
}

function GuideHome({ session }) {
  const index = usePoll(() => api('/api/guide'));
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
      <PageHeader title="Guide" description="Every task a pipeline step can call, and the references for writing a pipeline." />
      <Panel plain poll={index}>
        {(d) => {
          if (!d.tasks.length && !d.references.length) return <Empty>No pages in this build.</Empty>;
          const q = text.trim().toLowerCase();
          const found = filterTasks(d.tasks, { text });
          const shown = filterTasks(found, { category });
          const refsFound = d.references.filter((r) => r.title.toLowerCase().includes(q));
          const refs = !category || category === WRITING ? refsFound : [];
          const n = (c) => found.filter((t) => t.category === c).length;
          const pill = (id, label, count) => ({ id, label: <>{label} <span className="ml-1 text-xs font-normal tabular-nums">{count}</span></> });
          const open = (e) => {
            e.preventDefault();
            const first = shown[0] ?? refs[0]; // as the page lists them
            if (q && first) navigate(pagePath(first.page));
          };
          return (
            <>
              <form ref={box} role="search" onSubmit={open}>
                <Toolbar searchLabel="Search the Guide" search={text} onSearch={setText} count={`${shown.length + refs.length} of ${d.tasks.length + d.references.length} pages`}>
                  <span className="text-sm text-ink-2 max-sm:hidden">
                    <kbd className="rounded-chip border border-edge px-1 font-mono text-xs">/</kbd> to search, <kbd className="rounded-chip border border-edge px-1 font-mono text-xs">Enter</kbd> opens the first result
                  </span>
                </Toolbar>
              </form>
              <Tabs label="Category" tabs={[pill('', 'All', found.length + refsFound.length), ...byCategory(d.tasks).map((g) => pill(g.category, g.category, n(g.category))), pill(WRITING, WRITING, refsFound.length)]} value={category} onChange={setCategory} />
              {!q && !category && session?.can('tasks.view') && <PluginTasks mayImport={session.can('tasks.import')} />}
              {shown.length === 0 && refs.length === 0 ? (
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
                      <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{g.tasks.length}</span>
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
              {refs.length > 0 && (
                <section className={shown.length ? 'mt-[34px]' : undefined} aria-labelledby="guide-refs">
                  <h2 id="guide-refs" className={`${H2} mb-2.5`}>
                    {WRITING}
                    <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{refs.length}</span>
                  </h2>
                  <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(230px,100%),1fr))] gap-3">
                    {refs.map((r) => (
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
  const toast = useToast();
  const plugins = (list.data?.items ?? []).filter((t) => t.plugin);
  if (!plugins.length && !mayImport) return null;
  const done = (task) => {
    setImporting(false);
    if (task) {
      toast(`${task.name} ${task.version} imported`);
      list.reload();
    }
  };
  return (
    <section className="mb-[34px]" aria-labelledby="guide-plugins">
      <div className="mb-2.5 flex items-center justify-between gap-3">
        <h2 id="guide-plugins" className={H2}>
          Plugin tasks
          <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{plugins.length}</span>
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
      {importing && <ImportTask onClose={done} />}
    </section>
  );
}

// importTask posts a bundle zip to POST /api/tasks/import, which api() does not send.
async function importTask(file) {
  let res;
  try {
    res = await fetch('/api/tasks/import', { method: 'POST', headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/zip' }, body: file });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const data = await res.json().catch(() => null);
  if (res.ok) return data;
  const m = data?.error?.message ?? `the server answered HTTP ${res.status}`;
  throw new ApiError(res.status, data?.error?.code ?? '', m.charAt(0).toUpperCase() + m.slice(1) + '.');
}

function ImportTask({ onClose }) {
  const [file, setFile] = useState(null);
  const act = useAction();
  const submit = async () => {
    const r = await act.run(() => importTask(file));
    if (r) onClose(r.value);
  };
  return (
    <Dialog title="Import task" onClose={() => onClose(null)} onSubmit={submit} submitLabel="Import task" busy={act.busy} error={act.error}>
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

// Neighbours leads to the page before and after this one, in its category or among the references.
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

function GuidePage({ page }) {
  const doc = usePoll(() => api('/api/guide/' + encodeURIComponent(page)), null, [page]);
  // The index gives a task page its category; a reference page has none.
  const index = usePoll(() => api('/api/guide'));
  const task = index.data?.tasks.find((t) => t.page === page);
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
          </>
        }
      />
      {/* the content's own width decides, not the window's, so the Text size zoom and a folded sidebar
          count; below 1040px the outline would cut off a task's inputs table */}
      <div className="@container">
        <div className={long ? 'grid gap-x-6 @min-[1040px]:grid-cols-[minmax(0,1fr)_200px]' : undefined}>
          <div className="min-w-0">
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
const MINOR = 'scroll-mt-16 text-[15px] font-bold font-stretch-[108%] focus:outline-none';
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
    default:
      return null;
  }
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
