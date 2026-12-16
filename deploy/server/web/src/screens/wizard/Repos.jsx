// SPDX-License-Identifier: Apache-2.0
//
// Step 2, Select: every repository of the connection, read in one call (all=true) and grouped by
// project, with a filter bar that narrows them in the browser; or, when the kind has no list or the
// call fails, a typed repository path that a Check reads from the host so a typo is caught here. A
// host limit (429) is not a failure of the list: the wait shows with a Retry.
import { useEffect, useRef, useState } from 'react';
import { api } from '../../lib/api.js';
import { failure, filterRepos, groupRepos, listMode } from '../../lib/wizard.js';
import { useAction } from '../../hooks.js';
import { Diagnostics } from '../../ui/Diagnostics.jsx';
import { Dots } from '../../ui/Dots.jsx';
import { Empty } from '../../ui/Empty.jsx';
import { Field } from '../../ui/Field.jsx';
import { Glyph } from '../../ui/Glyph.jsx';
import { Select } from '../../ui/Select.jsx';
import { ListSkeleton } from '../../ui/Skeleton.jsx';
import { BranchGlyph, FolderGlyph, LIST, ROW_BUTTON, ROW_RULE, RepoGlyph } from './parts.jsx';

export default function Repos({ project, conn, conns, state, onConnection, onPick }) {
  const [text, setText] = useState('');
  const [typed, setTyped] = useState(false);
  const [list, setList] = useState({ items: [], truncated: false, listable: true, loading: true, error: null });
  const live = useRef(0);

  const load = async () => {
    const id = ++live.current;
    setList((l) => ({ ...l, loading: true, error: null }));
    try {
      const r = await api(`/api/connections/${conn.id}/repositories?all=true`);
      if (id === live.current) setList({ items: r.items, truncated: r.truncated, listable: r.listable, loading: false, error: null });
    } catch (error) {
      if (id !== live.current) return;
      // a host limit keeps the list as it was, with a Retry; any other failure falls back to typing
      if (error.status === 429) setList((l) => ({ ...l, loading: false, error }));
      else setList({ items: [], truncated: false, listable: false, loading: false, error });
    }
  };
  useEffect(() => {
    setText('');
    setTyped(false);
    load();
  }, [conn.id]);

  if (typed || listMode(list) === 'typed') {
    return <Typed project={project} conn={conn} state={state} error={list.error} onPick={onPick} />;
  }
  const options = conns.map((c) => ({ value: c.name, label: c.name }));
  return (
    <div>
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
          <button type="button" disabled={list.loading} onClick={load}>
            Retry
          </button>
        </div>
      )}
      <Repositories list={list} q={text.trim()} onPick={onPick} onType={() => setTyped(true)} />
    </div>
  );
}

// Repositories shows the list as a tree: one folder per namespace (the project on an ms-git-repos host, the
// owner or group elsewhere), closed until opened, open at once when a filter is typed or there is
// only one folder. Expand all and Collapse all set every folder. A list cut at the server's limit
// says so and offers the typed path.
function Repositories({ list, q, onPick, onType }) {
  const [open, setOpen] = useState({}); // folder -> true or false; a folder not in it takes the default
  if (list.error && list.items.length === 0) return null; // the alert above says why
  if (list.loading && list.items.length === 0)
    return (
      <div className={LIST}>
        <ListSkeleton rows={4} label="Loading repositories" />
      </div>
    );
  const items = filterRepos(list.items, q);
  const truncated = list.truncated && (
    <p className="mt-4 text-ink-2" role="status">
      Only the first {list.items.length} repositories are listed.{' '}
      <button type="button" className="text" onClick={onType}>
        Type a repository path
      </button>
    </p>
  );
  if (items.length === 0) {
    return (
      <>
        <div className={LIST}>
          <Empty>{q ? `No repository matches “${q}”.` : 'This connection lists no repositories.'}</Empty>
        </div>
        {truncated}
      </>
    );
  }
  const tree = groupRepos(items);
  const folders = tree.filter((t) => t.group !== '');
  const isOpen = (g) => open[g] ?? (Boolean(q) || folders.length === 1);
  const setAll = (v) => setOpen(Object.fromEntries(folders.map((t) => [t.group, v])));
  return (
    <>
      {folders.length > 1 && (
        <div className="mb-2 flex items-center gap-2 text-sm">
          <span className="text-ink-2" role="status">
            {folders.length} folders, {items.length} repositories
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
      {truncated}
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
        {act.busy && <Dots />}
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
