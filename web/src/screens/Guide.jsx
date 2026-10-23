// SPDX-License-Identifier: Apache-2.0
//
// Guide (plan R49-R54, R58): the task catalogue and the authoring references, read-only and outside
// any project. /guide is the home: the references, then every task grouped by category in README
// order, with text search and the tier and availability filters. /guide/{page} renders one page
// from the server's block tree (ADR 0022 "Guide"): each block becomes a React element and every
// string React text, so markup in a page shows as text and no HTML string is ever parsed (R54).
// Guide links are plain same-origin links, which the shell sends through navigate; a link to a
// heading on the page in view scrolls to it.
import { useEffect, useState } from 'react';
import { api } from '../lib/api.js';
import { byCategory, filterTasks, plain, status, tiers } from '../lib/guide.js';
import { usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Empty } from '../ui/Empty.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import './guide.css';

const pagePath = (page, anchor) => '/guide/' + encodeURIComponent(page) + (anchor ? '#' + encodeURIComponent(anchor) : '');

export default function Guide({ page }) {
  return page ? <GuidePage page={page} /> : <GuideHome />;
}

function GuideHome() {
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
      <Panel poll={index} className="flush">
        {(d) => {
          const shown = filterTasks(d.tasks, { text, tier, available });
          return (
            <>
              <section className="guide-refs" aria-labelledby="guide-refs">
                <h2 id="guide-refs">Writing pipelines</h2>
                <ul>
                  {d.references.map((r) => (
                    <li key={r.page}>
                      <a href={pagePath(r.page)}>{r.title}</a>
                    </li>
                  ))}
                </ul>
              </section>
              <Toolbar searchLabel="Search tasks" search={text} onSearch={setText} count={`${shown.length} of ${d.tasks.length} tasks`}>
                <label>
                  <span className="sr-only">Tier</span>
                  <select className="guide-tier" value={tier} onChange={(e) => setTier(e.target.value)}>
                    <option value="">All tiers</option>
                    {tiers(d.tasks).map((t) => (
                      <option key={t.tier} value={t.tier}>
                        {t.tier}, {t.meaning}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  <span className="sr-only">Availability</span>
                  <select value={available} onChange={(e) => setAvailable(e.target.value)}>
                    <option value="">Any availability</option>
                    <option value="yes">Available</option>
                    <option value="no">Not in v1</option>
                  </select>
                </label>
              </Toolbar>
              {shown.length === 0 ? (
                <Empty
                  action={
                    <button type="button" onClick={clear}>
                      Clear search and filters
                    </button>
                  }
                >
                  No task matches this search and these filters.
                </Empty>
              ) : (
                byCategory(shown).map((g) => (
                  <section key={g.category} className="guide-category" aria-labelledby={`guide-${g.category}`}>
                    <h2 id={`guide-${g.category}`}>
                      {g.category}
                      <span className="count">{g.tasks.length}</span>
                    </h2>
                    <div className="task-register">
                      <Table label={`${g.category} tasks`} head={['Task', 'Tier', 'Purpose', 'Availability']}>
                        {g.tasks.map((t) => (
                          <tr key={t.name}>
                            <td>
                              <a href={pagePath(t.page)}>{t.name}</a>
                            </td>
                            <td>{t.tier}</td>
                            <td>{t.purpose}</td>
                            <td>{t.available ? <Chip lamp="succeeded">{status(t)}</Chip> : <span className="muted">{status(t)}</span>}</td>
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
        title={doc.data?.title ?? 'Guide'}
        description={
          <>
            <a href="/guide">Guide</a>
            {task && `, ${task.category} task, tier ${task.tier}`}
          </>
        }
      />
      {task && (
        <p className="guide-status">
          <Chip lamp={task.available ? 'succeeded' : 'disabled'}>{status(task)}</Chip>
        </p>
      )}
      <Panel poll={doc} className="flush">
        {(d) => (
          <article className="guide-page">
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

function Block({ block: b, label }) {
  switch (b.type) {
    case 'heading': {
      // The page title is the screen's h1, so the page's own headings start at h2.
      const H = `h${Math.min(Math.max(b.level ?? 2, 2), 6)}`;
      return (
        <H id={b.id} tabIndex={b.id ? -1 : undefined}>
          <Inlines list={b.inlines} />
        </H>
      );
    }
    case 'paragraph':
      return (
        <p>
          <Inlines list={b.inlines} />
        </p>
      );
    case 'quote':
      return (
        <blockquote>
          <Blocks blocks={b.blocks} />
        </blockquote>
      );
    case 'list': {
      const L = b.ordered ? 'ol' : 'ul';
      return (
        <L>
          {(b.items ?? []).map((item, i) => (
            <li key={i}>
              <Blocks blocks={item} />
            </li>
          ))}
        </L>
      );
    }
    case 'table': {
      const right = (i) => b.align?.[i] === 'right';
      return (
        <Table label={label || 'Table'} head={(b.header ?? []).map((h, i) => ({ label: <Inlines list={h} />, num: right(i) }))}>
          {(b.rows ?? []).map((r, i) => (
            <tr key={i}>
              {r.map((cell, j) => (
                <td key={j} className={right(j) ? 'num' : undefined}>
                  <Inlines list={cell} />
                </td>
              ))}
            </tr>
          ))}
        </Table>
      );
    }
    case 'code':
      return (
        // Focusable so a keyboard can scroll a wide example sideways.
        <pre tabIndex={0}>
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
      return <code>{n.text ?? ''}</code>;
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
