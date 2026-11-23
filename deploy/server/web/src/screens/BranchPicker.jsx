// SPDX-License-Identifier: Apache-2.0
//
// BranchPicker: the Browse branches part of the Branch control dialog (docs/web-ui.md section 8).
// It finds correct ref names instead of remembering them - a connection, then one of its
// repositories, then that repository's branches, which Add selected writes into the Allowed
// branches textarea as full refs. The textarea stays the source of truth: the check is per
// environment, not per repository, so nothing here is stored, and a glob can only be typed.
// Nothing loads until Browse branches is pressed; the repository list and the branch list reach the
// git host, so each runs only when the user chooses the thing above it, and a failure leaves the
// typed list untouched.
// Props: id (environment id), project, lines (the textarea's lines), onAdd(lines), onFocusLines().
import { useId, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { fullRef, mergeBranches } from '../lib/checks.js';
import { allPages } from '../lib/dashboard.js';
import { failure } from '../lib/wizard.js';
import { usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Empty } from '../ui/Empty.jsx';
import { LABEL } from '../ui/Field.jsx';
import { Select } from '../ui/Select.jsx';
import { Loading, Skeleton } from '../ui/Skeleton.jsx';

export default function BranchPicker({ id, project, lines, onAdd, onFocusLines }) {
  const [open, setOpen] = useState(false);
  const panel = useId();
  // The button stays where it is when the picker opens, so the focus never leaves the dialog's trap.
  return (
    <>
      <p className="mb-3.5">
        <button type="button" className="text" aria-expanded={open} aria-controls={panel} onClick={() => setOpen(!open)}>
          Browse branches
        </button>
      </p>
      {open && (
        <div id={panel}>
          <Browse id={id} project={project} lines={lines} onAdd={onAdd} onFocusLines={onFocusLines} />
        </div>
      )}
    </>
  );
}

// useFetch runs load on demand and keeps only its newest answer, so the branches of a repository
// the user has moved on from cannot replace the list they are reading.
function useFetch() {
  const [state, setState] = useState({ data: null, loading: false, error: null });
  const live = useRef(0);
  const run = (load) => {
    const call = ++live.current;
    setState({ data: null, loading: true, error: null });
    return load().then(
      (data) => call === live.current && setState({ data, loading: false, error: null }),
      (error) => call === live.current && setState({ data: null, loading: false, error }),
    );
  };
  return { ...state, run, clear: () => (live.current++, setState({ data: null, loading: false, error: null })) };
}

// Browse is the picker once it is open. The connections and the kinds are the server's own lists,
// not the host's, so they load here; only a kind with a repository list API can be browsed.
function Browse({ id, project, lines, onAdd, onFocusLines }) {
  const conns = usePoll(async () => {
    const [kinds, items] = await Promise.all([api('/api/connection-kinds'), allPages(api, `/api/connections?project=${encodeURIComponent(project)}`)]);
    const listable = kinds.items.filter((k) => k.git && k.listsRepositories);
    return items.filter((c) => c.project === project && listable.some((k) => k.kind === c.kind));
  }, null, [project]);
  const [conn, setConn] = useState('');
  const [repo, setRepo] = useState('');
  const [picked, setPicked] = useState([]);
  const [added, setAdded] = useState('');
  const repos = useFetch();
  const branches = useFetch();
  const box = useRef(null);
  // A Retry unmounts itself as the call starts, so the focus moves to the picker before it goes.
  const retry = (again) => () => {
    box.current?.focus();
    again();
  };

  const loadRepos = (name) =>
    repos.run(() => api(`/api/environments/${id}/repositories?all=true&connection=${encodeURIComponent(name)}`));
  const loadBranches = (name, path) =>
    branches.run(() => api(`/api/environments/${id}/branches`, { method: 'POST', body: { connection: name, repo: path } }));
  const chooseConn = (name) => {
    setConn(name);
    setRepo('');
    setPicked([]);
    setAdded('');
    branches.clear();
    loadRepos(name);
  };
  const chooseRepo = (path) => {
    setRepo(path);
    setPicked([]);
    setAdded('');
    loadBranches(conn, path);
  };
  // Focus leaves for the textarea it wrote to: the Add button is about to be disabled again, and
  // the list the user came from is where the refs now are.
  const addPicked = () => {
    onAdd(mergeBranches(lines, picked));
    setAdded(`Added ${picked.length} ${picked.length === 1 ? 'branch' : 'branches'} to Allowed branches.`);
    setPicked([]);
    onFocusLines();
  };

  if (conns.loading) {
    return (
      <Loading label="Loading connections" className="mb-3.5">
        <Skeleton className="h-9 w-full" />
      </Loading>
    );
  }
  if (conns.error || (conns.data ?? []).length === 0) {
    return (
      <p className="mb-3.5 text-ink-2" role="status">
        {conns.error ? failure(conns.error) : `No connection in ${project} can list its repositories.`} Type the refs instead.
      </p>
    );
  }
  return (
    <div ref={box} tabIndex={-1} className="mb-3.5 rounded-ctl bg-tint px-3.5 pt-3.5 pb-1">
      <Select label="Connection" value={conn} options={conns.data.map((c) => ({ value: c.name, label: c.name }))} onChange={chooseConn} />
      {conn && (
        <Stage busy={repos.loading} busyLabel="Loading repositories" error={repos.error} onRetry={retry(() => loadRepos(conn))}>
          {repos.data &&
            (repos.data.items.length === 0 ? (
              <Empty>{repos.data.listable ? `${conn} lists no repository.` : `${conn} cannot list its repositories.`}</Empty>
            ) : (
              <>
                <Select label="Repository" value={repo} options={repos.data.items.map((r) => ({ value: r.path, label: r.path }))} onChange={chooseRepo} />
                {repos.data.truncated && (
                  <p className="mb-3.5 text-sm text-ink-2" role="status">
                    Only the first {repos.data.items.length} repositories are listed. Type a ref the picker does not reach.
                  </p>
                )}
              </>
            ))}
        </Stage>
      )}
      {conn && repo && (
        <Stage busy={branches.loading} busyLabel="Reading branches" error={branches.error} onRetry={retry(() => loadBranches(conn, repo))}>
          {branches.data && <Branches data={branches.data} repo={repo} lines={lines} picked={picked} onPick={setPicked} onAdd={addPicked} added={added} />}
        </Stage>
      )}
    </div>
  );
}

// Stage is one step of the picker: its progress while the host call runs, its failure with a Retry
// (the dialog's own error slot stays for Save, so a failed browse never looks like a failed save),
// or the step itself.
function Stage({ busy, busyLabel, error, onRetry, children }) {
  if (busy) {
    return (
      <Loading label={busyLabel} className="mb-3.5">
        <Skeleton className="h-9 w-full" />
      </Loading>
    );
  }
  if (error) {
    return (
      <div className="mb-3.5">
        <Diagnostics error={failure(error)} />
        <button type="button" onClick={onRetry}>
          Retry
        </button>
      </div>
    );
  }
  return children;
}

// Branches is the branch list as checkboxes: one already in the typed list is checked and cannot be
// unchecked, since the picker only adds. Add selected is the only write, and it writes full refs.
function Branches({ data, repo, lines, picked, onPick, onAdd, added }) {
  const have = new Set((lines ?? []).filter((l) => l.trim()).map(fullRef));
  const toggle = (b) => onPick(picked.includes(b) ? picked.filter((x) => x !== b) : [...picked, b]);
  if (data.branches.length === 0) {
    return <Empty>{repo} has no branch yet.</Empty>;
  }
  return (
    <fieldset className="mb-3.5">
      <legend className={LABEL}>Branches of {repo}</legend>
      <ul className="mt-1 max-h-52 overflow-y-auto rounded-ctl border border-edge bg-panel px-3 py-2">
        {data.branches.map((b) => {
          const stored = have.has(fullRef(b));
          return (
            <li key={b}>
              <label className="flex items-center gap-2 py-1 max-sm:min-h-11 [&>input]:size-4 [&>input]:flex-none">
                <input type="checkbox" checked={stored || picked.includes(b)} disabled={stored} onChange={() => toggle(b)} />
                <span className="min-w-0 flex-1 truncate">{b}</span>
                {b === data.defaultBranch && <span className="shrink-0 rounded-chip bg-tint px-2 py-px text-xs font-semibold text-ink-2">default</span>}
                {stored && <span className="shrink-0 text-sm text-ink-2">allowed</span>}
              </label>
            </li>
          );
        })}
      </ul>
      {data.truncated && (
        <p className="mt-1 text-sm text-ink-2" role="status">
          Only the first {data.branches.length} branches are listed. Type a ref, or a pattern such as refs/heads/release/*, for one that is not here.
        </p>
      )}
      <p className="mt-2 flex flex-wrap items-center gap-3">
        <button type="button" disabled={picked.length === 0} onClick={onAdd}>
          Add selected
        </button>
        <span className="text-sm text-ink-2" role="status">
          {added}
        </span>
      </p>
    </fieldset>
  );
}
