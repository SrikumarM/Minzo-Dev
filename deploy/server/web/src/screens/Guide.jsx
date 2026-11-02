// SPDX-License-Identifier: Apache-2.0
//
// Guide (plan R49-R54, R58): the task catalogue and the authoring references, read-only and outside
// any project. /guide is the home: the references, then every task grouped by category in README
// order, with text search and the tier and availability filters. /guide/{page} renders one page
// from the server's block tree (ADR 0022 "Guide"): each block becomes a React element and every
// string React text, so markup in a page shows as text and no HTML string is ever parsed (R54).
// Guide links are plain same-origin links, which the shell sends through navigate; a link to a
// heading on the page in view scrolls to it. The home also lists the imported plugin tasks, with an
// Import button for tasks.import (ADR 0029).
import { useEffect, useState } from 'react';
import { ApiError, api } from '../lib/api.js';
import { byCategory, filterTasks, plain, status, tiers } from '../lib/guide.js';
import { goBack, useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { H2, Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';

// REGISTER lays out a task table of the Guide home and of Tasks: fixed columns, so the Guide's
// category tables read as one table, and below 640px each task stacks: the name, then the middle
// columns, then availability.
export const REGISTER = [
  '[&_table]:table-fixed [&_th:nth-child(1)]:w-[24%] [&_th:nth-child(2)]:w-[72px] [&_th:nth-child(4)]:w-[22%]',
  '[&_td:first-child]:[overflow-wrap:anywhere] [&_td:first-child_a]:font-semibold [&_td:nth-child(2)]:text-ink-2',
  'max-sm:[&_thead]:hidden max-sm:[&_tr]:grid max-sm:[&_tr]:grid-cols-[48px_minmax(0,1fr)] max-sm:[&_tr]:gap-x-3 max-sm:[&_tr]:gap-y-1',
  'max-sm:[&_tr]:border-b max-sm:[&_tr]:border-rule max-sm:[&_tr]:py-3',
  'max-sm:[&_td]:border-0 max-sm:[&_td]:px-0 max-sm:[&_td]:py-0 max-sm:[&_td:first-child]:col-span-full max-sm:[&_td:last-child]:col-start-2',
].join(' ');

const pagePath = (page, anchor) => '/guide/' + encodeURIComponent(page) + (anchor ? '#' + encodeURIComponent(anchor) : '');

export default function Guide({ page, session }) {
  return page ? <GuidePage page={page} /> : <GuideHome session={session} />;
}

function GuideHome({ session }) {
  const index = usePoll(() => api('/api/guide'));
  const [text, setText] = useState('');
  const [tier, setTier] = useState('');
  const [available, setAvailable] = useState('');
  const clear = () => {
    setText('');
    setTier('');
    setAvailable('');
  };
  return (
    <>
      <PageHeader title="Guide" description="Every task a pipeline step can call, and the references for writing a pipeline." />
      <Panel poll={index}>
        {(d) => {
          if (!d.tasks.length && !d.references.length) return <Empty>No pages in this build.</Empty>;
          const shown = filterTasks(d.tasks, { text, tier, available });
          return (
            <>
              <section className="mb-[34px]" aria-labelledby="guide-refs">
                <h2 id="guide-refs" className={`${H2} mb-2.5`}>
                  Writing pipelines
                </h2>
                <ul className="flex flex-wrap gap-x-6 gap-y-2 border-t-2 border-b border-ink border-b-rule px-1.5 py-3">
                  {d.references.map((r) => (
                    <li key={r.page}>
                      <a className="font-semibold" href={pagePath(r.page)}>
                        {r.title}
                      </a>
                    </li>
                  ))}
                </ul>
              </section>
              {session?.can('tasks.view') && <PluginTasks mayImport={session.can('tasks.import')} />}
              <Toolbar searchLabel="Search tasks" search={text} onSearch={setText} count={`${shown.length} of ${d.tasks.length} tasks`}>
                <label className="w-[200px] max-sm:w-full">
                  <span className="sr-only">Tier</span>
                  <select value={tier} onChange={(e) => setTier(e.target.value)}>
                    <option value="">All tiers</option>
                    {tiers(d.tasks).map((t) => (
                      <option key={t.tier} value={t.tier}>
                        {t.tier}, {t.meaning}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="w-[180px] max-sm:w-full">
                  <span className="sr-only">Availability</span>
                  <select value={available} onChange={(e) => setAvailable(e.target.value)}>
                    <option value="">Any availability</option>
                    <option value="yes">Available</option>
                    <option value="no">Not in v1</option>
                  </select>
                </label>
              </Toolbar>
              {shown.length === 0 ? (
                <div className="border-t-2 border-ink">
                  <Empty
                    action={
                      <button type="button" onClick={clear}>
                        Clear search and filters
                      </button>
                    }
                  >
                    No task matches this search and these filters.
                  </Empty>
                </div>
              ) : (
                byCategory(shown).map((g, i) => (
                  <section key={g.category} className={i ? 'mt-[34px]' : undefined} aria-labelledby={`guide-${g.category}`}>
                    <h2 id={`guide-${g.category}`} className={`${H2} mb-2.5`}>
                      {g.category}
                      <span className="ml-2 text-base font-semibold text-ink-2 tabular-nums font-stretch-100%">{g.tasks.length}</span>
                    </h2>
                    <div className={REGISTER}>
                      <Table label={`${g.category} tasks`} head={['Task', 'Tier', 'Purpose', 'Availability']}>
                        {g.tasks.map((t) => (
                          <tr key={t.name}>
                            <td>
                              <a href={pagePath(t.page)}>{t.name}</a>
                            </td>
                            <td>{t.tier}</td>
                            <td>{t.purpose}</td>
                            <td>{t.available ? <Chip lamp="succeeded">{status(t)}</Chip> : <span className="text-sm text-ink-2">{status(t)}</span>}</td>
                          </tr>
                        ))}
                      </Table>
                    </div>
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
        <div className="border-t-2 border-ink">
          <Empty>No plugin task is imported. Import a bundle zip with task.yaml at its root.</Empty>
        </div>
      ) : (
        <div className={REGISTER}>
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
    res = await fetch('/api/tasks/import', { method: 'POST', headers: { 'X-Requested-With': 'ci', 'Content-Type': 'application/zip' }, body: file });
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

function GuidePage({ page }) {
  const doc = usePoll(() => api('/api/guide/' + encodeURIComponent(page)), null, [page]);
  // The index gives a task page its status (R51); a reference page has none.
  const index = usePoll(() => api('/api/guide'));
  const task = index.data?.tasks.find((t) => t.page === page);

  // A link from another page to a heading here lands once the page has loaded.
  useEffect(() => {
    if (doc.data && location.hash) jump(decodeURIComponent(location.hash.slice(1)));
  }, [doc.data]);

  return (
    <>
      <PageHeader
        back={
          <button type="button" className="icon mt-1 shrink-0" aria-label="Back" onClick={() => goBack('/guide')}>
            <Glyph name="back" size={20} />
          </button>
        }
        title={doc.data?.title ?? 'Guide'}
        description={
          <>
            <a className="font-semibold" href="/guide">
              Guide
            </a>
            {task && `, ${task.category} task, tier ${task.tier}`}
          </>
        }
      />
      {task && (
        <p data-testid="task-status" className="mb-5 [&>span]:whitespace-normal">
          <Chip lamp={task.available ? 'succeeded' : 'disabled'}>{status(task)}</Chip>
        </p>
      )}
      <Panel poll={doc}>
        {(d) => (
          <article className="max-w-[960px]">
            <Blocks blocks={d.blocks} />
          </article>
        )}
      </Panel>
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
const MINOR = 'mt-6 first:mt-0 scroll-mt-16 text-[15px] font-bold font-stretch-[108%] focus:outline-none';
const HEADING = {
  h2: `mt-8 first:mt-0 scroll-mt-16 ${H2} focus:outline-none`,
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
        <H id={b.id} tabIndex={b.id ? -1 : undefined} className={HEADING[H]}>
          <Inlines list={b.inlines} />
        </H>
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
          <Table label={label || 'Table'} head={(b.header ?? []).map((h, i) => ({ label: <Inlines list={h} />, num: right(i) }))}>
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
        // Focusable so a keyboard can scroll a wide example sideways.
        <pre tabIndex={0} className={`${FLOW} overflow-x-auto rounded-ctl bg-log px-3.5 py-3 leading-relaxed text-log-ink`}>
          <code>{b.text ?? ''}</code>
        </pre>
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
