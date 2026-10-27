// SPDX-License-Identifier: Apache-2.0
//
// Step 2, Select: a filter bar over the connection's repository list (25 a page, Load more), or,
// when the kind has no list or the call fails, a typed repository path that a Check reads from the
// host so a typo is caught here. A host limit (429) is not a failure of the list: the list stays,
// with the wait and a Retry.
import { useEffect, useRef, useState } from 'react';
import { api } from '../../lib/api.js';
import { failure, groupRepos, listMode, SEARCH_DEBOUNCE_MS } from '../../lib/wizard.js';
import { useAction } from '../../hooks.js';
import { Diagnostics } from '../../ui/Diagnostics.jsx';
import { Empty } from '../../ui/Empty.jsx';
import { Field } from '../../ui/Field.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { Select } from '../../ui/Select.jsx';
import { BranchGlyph, FolderGlyph, LIST, ROW_BUTTON, ROW_RULE, RepoGlyph } from './parts.jsx';

const PAGE = 25;

export default function Repos({ project, conn, conns, state, onConnection, onPick }) {
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  const [list, setList] = useState({ items: [], next: null, listable: true, loading: true, error: null });
  const live = useRef(0);

  useEffect(() => {
    const t = setTimeout(() => setQ(text.trim()), SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [text]);

  const load = async (cursor) => {
    const id = ++live.current;
    setList((l) => ({ ...l, loading: true, error: null, items: cursor ? l.items : [] }));
    try {
      const r = await api(`/api/connections/${conn.id}/repositories?limit=${PAGE}&q=${encodeURIComponent(q)}${cursor ? '&cursor=' + encodeURIComponent(cursor) : ''}`);
      if (id === live.current) setList((l) => ({ items: cursor ? [...l.items, ...r.items] : r.items, next: r.nextCursor, listable: r.listable, loading: false, error: null }));
    } catch (error) {
      if (id !== live.current) return;
      // a host limit keeps the list as it was, with a Retry; any other failure falls back to typing
      if (error.status === 429) setList((l) => ({ ...l, loading: false, error, retryAt: cursor ?? null }));
      else setList({ items: [], next: null, listable: false, loading: false, error });
    }
  };
  useEffect(() => {
    load(null);
  }, [conn.id, q]);
  useEffect(() => {
    setText('');
    setQ('');
  }, [conn.id]);

  if (listMode(list) === 'typed') {
    return <Typed project={project} conn={conn} state={state} error={list.error} onPick={onPick} />;
  }
  const options = conns.map((c) => ({ value: c.name, label: c.name }));
  return (
    <div className="max-w-[960px]">
      <div className="mb-4 flex flex-wrap items-center gap-x-4 rounded-ctl bg-tint px-3 py-1.5 text-ink-2 max-sm:gap-y-1">
        <label className="flex min-w-48 flex-[1_1_240px] items-center gap-2">
          <Glyph name="search" />
          <span className="sr-only">Filter by keywords</span>
          <input
            type="search"
            placeholder="Filter by keywords"
            className="min-w-0 flex-1 border-0 bg-transparent px-0 shadow-none outline-none placeholder:text-ink-2 focus-visible:outline-none"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </label>
        <div className="w-56 max-sm:w-full [&>div]:mb-0">
          <Select label="Connection" hideLabel value={conn.name} options={options} onChange={onConnection} />
        </div>
        <button type="button" className="icon border-transparent" aria-label="Clear filter" onClick={() => setText('')}>
          <Glyph name="close" />
        </button>
      </div>
      {list.error && (
        <div className="mb-4 flex flex-wrap items-center gap-3 rounded-ctl bg-wait-tint px-3.5 py-2.5 text-wait" role="alert">
          <p className="min-w-0 flex-1">{failure(list.error)}</p>
          <button type="button" disabled={list.loading} onClick={() => load(list.retryAt)}>
            Retry
          </button>
        </div>
      )}
      <Repositories list={list} q={q} onPick={onPick} onMore={() => load(list.next)} />
    </div>
  );
}

// Repositories shows the list as a tree: one folder per namespace (the project on Azure DevOps, the
// owner or group elsewhere), closed until opened, open at once when a filter is typed or there is
// only one folder. Expand all and Collapse all set every folder.
function Repositories({ list, q, onPick, onMore }) {
  const [open, setOpen] = useState({}); // folder -> true or false; a folder not in it takes the default
  if (list.error && list.items.length === 0) return null; // the alert above says why
  if (list.loading && list.items.length === 0) return <p className={`${LIST} py-4 text-ink-2`}>Loading repositories</p>;
  if (list.items.length === 0 && !list.next) {
    return (
      <div className={LIST}>
        <Empty>{q ? `No repository matches “${q}”.` : 'This connection lists no repositories.'}</Empty>
      </div>
    );
  }
  const tree = groupRepos(list.items);
  const folders = tree.filter((t) => t.group !== '');
  const isOpen = (g) => open[g] ?? (Boolean(q) || folders.length === 1);
  const setAll = (v) => setOpen(Object.fromEntries(folders.map((t) => [t.group, v])));
  return (
    <>
      {folders.length > 1 && (
        <div className="mb-2 flex items-center gap-2 text-sm">
          <span className="text-ink-2" role="status">
            {folders.length} folders, {list.items.length} repositories{list.next ? ' so far' : ''}
          </span>
          <button type="button" className="text" onClick={() => setAll(true)}>
            Expand all
          </button>
          <button type="button" className="text" onClick={() => setAll(false)}>
            Collapse all
          </button>
        </div>
      )}
      <ul className={LIST} aria-label="Repositories">
        {tree.map((t) =>
          t.group === '' ? (
            t.items.map((r) => <RepoRow key={r.path} r={r} label={r.path} onPick={onPick} />)
          ) : (
            <li key={t.group} className={ROW_RULE}>
              <button type="button" className={ROW_BUTTON} aria-expanded={isOpen(t.group)} onClick={() => setOpen({ ...open, [t.group]: !isOpen(t.group) })}>
                <FolderGlyph open={isOpen(t.group)} />
                <span className="min-w-0 flex-1 truncate text-lg">{t.group}</span>
                <span className="text-ink-2">{t.items.length}</span>
                <span className={`shrink-0 transition-transform ${isOpen(t.group) ? '' : '-rotate-90'}`}>
                  <Glyph name="chevron" size={18} />
                </span>
              </button>
              {isOpen(t.group) && (
                <ul className="ml-[22px] border-l border-rule" aria-label={`Repositories of ${t.group}`}>
                  {t.items.map((r) => (
                    <RepoRow key={r.path} r={r} label={r.name} onPick={onPick} />
                  ))}
                </ul>
              )}
            </li>
          ),
        )}
      </ul>
      {list.next && (
        <div className="mt-4">
          <button type="button" disabled={list.loading} onClick={onMore}>
            {list.loading ? 'Loading' : 'Load more'}
          </button>
        </div>
      )}
    </>
  );
}

// RepoRow is one repository: its name, default branch and description. Its button names the full
// path, so a leaf under a folder still says which repository it picks.
function RepoRow({ r, label, onPick }) {
  return (
    <li className={ROW_RULE}>
      <button type="button" className={ROW_BUTTON} aria-label={r.path} onClick={() => onPick(r.path, r.defaultBranch)}>
        <RepoGlyph />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-lg">{label}</span>
          <span className="flex items-center gap-3 text-ink-2">
            {r.defaultBranch && (
              <span className="inline-flex shrink-0 items-center gap-1">
                <BranchGlyph size={14} />
                {r.defaultBranch}
              </span>
            )}
            {r.description && <span className="truncate">{r.description}</span>}
          </span>
        </span>
      </button>
    </li>
  );
}

// Typed: the repository path by hand. Check asks the host for the repository's branches; a
// repository the host cannot read is a message here, not a failure at Save.
function Typed({ project, conn, state, error, onPick }) {
  const [repo, setRepo] = useState(state.repo);
  const [found, setFound] = useState(null); // {repo, defaultBranch, branches}
  const [branch, setBranch] = useState(state.branch);
  const act = useAction();
  const path = repo.trim().replace(/^\/+|\/+$/g, '');

  const check = async () => {
    if (!path) return;
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipeline-checks`, { method: 'POST', body: { connection: conn.name, repo: path } }));
    if (!res) return setFound(null);
    setFound({ repo: path, ...res.value });
    setBranch(res.value.branches.includes(state.branch) ? state.branch : res.value.defaultBranch);
  };
  const empty = found && found.branches.length === 0;
  return (
    <form
      className="max-w-[640px]"
      onSubmit={(e) => {
        e.preventDefault();
        check();
      }}
    >
      <p className="mb-4 text-ink-2">
        {error ? `${failure(error)} Type the repository path instead.` : `${conn.name} cannot list its repositories. Type the repository path.`}
      </p>
      <Field label="Repository path" hint="The path under the connection, for example team/web.">
        <input
          value={repo}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            setRepo(e.target.value);
            setFound(null);
          }}
        />
      </Field>
      <button type="submit" disabled={!path || act.busy}>
        {act.busy ? 'Checking' : 'Check'}
      </button>
      <Diagnostics error={act.error && failure(act.error)} />
      {found && !empty && (
        <div className="mt-5">
          <Select label="Branch" value={branch} options={found.branches.map((b) => ({ value: b, label: b }))} onChange={setBranch} />
          <p className="mb-4 text-ink-2" role="status">
            {found.repo} was found. Its default branch is {found.defaultBranch}.
          </p>
          <button type="button" className="primary" onClick={() => onPick(found.repo, branch)}>
            Continue
          </button>
        </div>
      )}
      {empty && (
        <p className="mt-4 text-warn" role="status">
          {found.repo} has no branch yet. Push a first commit, then check again.
        </p>
      )}
    </form>
  );
}
