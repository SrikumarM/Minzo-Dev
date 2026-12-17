// SPDX-License-Identifier: Apache-2.0
//
// Step 3, Configure: the starters in the server's order (8 shown, Show more for the rest). The
// "Existing YAML file" starter opens a panel that checks a file on the branch.
import { useEffect, useId, useState } from 'react';
import { api } from '../../lib/api.js';
import { DEFAULT_PATH, checkKey, failure, found, suggest } from '../../lib/wizard.js';
import { useAction, usePoll } from '../../hooks.js';
import { Diagnostics } from '../../ui/Diagnostics.jsx';
import { Dots } from '../../ui/Dots.jsx';
import { Field } from '../../ui/Field.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { Panel } from '../../ui/Panel.jsx';
import { BranchPicker, LIST, ROW_BUTTON, ROW_RULE, StarterGlyph } from './parts.jsx';

const SHOWN = 8;

export default function Configure({ project, state, onBranch, onTemplate, onExisting }) {
  const starters = usePoll(() => api('/api/starters'), null, []);
  const [all, setAll] = useState(false);
  const [open, setOpen] = useState(state.template === 'existing');
  const items = starters.data?.items ?? [];
  const shown = all ? items : items.slice(0, SHOWN);
  return (
    <div>
      <div className="mb-5 flex flex-wrap items-end gap-x-8 gap-y-1">
        <p className="mb-3.5 flex min-h-9 min-w-0 items-center [overflow-wrap:anywhere] max-sm:mb-0">
          <span>
            Repository <strong className="font-semibold">{state.repo}</strong>
          </span>
        </p>
        <div className="w-64 max-sm:w-full">
          <BranchPicker project={project} state={state} onPick={onBranch} />
        </div>
      </div>
      <Panel poll={starters} empty={(d) => d.items.length === 0} emptyText="The server offers no starter pipelines.">
        {() => (
          <>
            <ul className={LIST} aria-label="Starter pipelines">
              {shown.map((s) => (
                <li key={s.id} className={ROW_RULE}>
                  <button
                    type="button"
                    className={ROW_BUTTON}
                    aria-expanded={s.id === 'existing' ? open : undefined}
                    onClick={() => (s.id === 'existing' ? setOpen(!open) : onTemplate(s.id))}
                  >
                    <StarterGlyph name={s.icon} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-lg">{s.title}</span>
                      <span className="block text-ink-2">{s.description}</span>
                    </span>
                  </button>
                  {s.id === 'existing' && open && <ExistingFile project={project} state={state} onContinue={onExisting} />}
                </li>
              ))}
            </ul>
            {!all && items.length > SHOWN && (
              <div className="mt-4">
                <button type="button" onClick={() => setAll(true)}>
                  Show more
                </button>
              </div>
            )}
          </>
        )}
      </Panel>
    </div>
  );
}

// ExistingFile checks a pipeline file on the branch. Opening it reads the branch once, so every
// YAML file on it is listed at once (at most 500), under any name, with a filter box; picking one
// checks it. A path can still be typed, which is the way in when the listing fails. The
// diagnostics of a typed path wait for a Check.
function ExistingFile({ project, state, onContinue }) {
  const id = useId();
  const [path, setPath] = useState(state.path || DEFAULT_PATH);
  const [result, setResult] = useState(null); // {key, shown, ...check}
  const [filter, setFilter] = useState('');
  const [listing, setListing] = useState(true); // the first read of the branch is under way
  const act = useAction();
  const key = checkKey(state.connection, state.repo, state.branch, path.trim());

  const run = async (at, quiet) => {
    const k = checkKey(state.connection, state.repo, state.branch, at);
    const res = await act.run(() =>
      api(`/api/projects/${encodeURIComponent(project)}/pipeline-checks`, { method: 'POST', body: { connection: state.connection, repo: state.repo, branch: state.branch, yamlPath: at } }),
    );
    if (!res) return;
    setResult({ ...res.value, key: k, shown: !quiet });
    if (quiet && !found(res.value) && res.value.candidates?.length) {
      // any file name is allowed; prefer one that reads like a pipeline file
      const list = res.value.candidates;
      const pick = list.find((c) => /pipeline/i.test(c)) ?? list[0];
      setPath((now) => (now.trim() === at ? pick : now)); // unless another path was typed meanwhile
    }
  };
  useEffect(() => {
    setResult(null);
    setListing(true);
    run(path.trim(), true).finally(() => setListing(false));
  }, [state.branch]);

  const current = result?.key === key ? result : null;
  const candidates = result?.candidates ?? [];
  const shown = suggest(candidates, filter);
  const submit = (e) => {
    e.preventDefault();
    if (path.trim() && !act.busy) run(path.trim(), false);
  };
  return (
    <form className="px-1.5 pb-5 pl-[46px] max-sm:pl-1.5" onSubmit={submit}>
      {candidates.length > 0 && (
        <div className="mb-3.5">
          <p className="mb-1 text-sm font-semibold text-ink-2" id={`${id}-files`}>
            YAML files on {state.branch} ({result.candidatesTruncated ? `the first ${candidates.length}` : candidates.length})
          </p>
          {candidates.length > 8 && (
            <input
              type="search"
              className="mb-1.5"
              aria-label={`Filter the YAML files on ${state.branch}`}
              placeholder="Filter by path"
              autoComplete="off"
              spellCheck={false}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          )}
          {shown.length === 0 && <p className="text-sm text-ink-2">No file path contains {filter.trim()}.</p>}
          <ul className="max-h-56 overflow-auto rounded-ctl border border-rule" aria-labelledby={`${id}-files`}>
            {shown.map((c) => (
              <li key={c} className={ROW_RULE}>
                <button
                  type="button"
                  className="flex min-h-9 w-full items-center justify-start rounded-none border-0 bg-transparent px-2.5 py-1.5 text-left font-mono text-sm font-normal whitespace-normal [overflow-wrap:anywhere] hover:bg-tint aria-pressed:bg-tint aria-pressed:font-semibold"
                  aria-pressed={c === path.trim()}
                  onClick={() => {
                    setPath(c);
                    run(c, false);
                  }}
                >
                  {c}
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {listing && !result && (
        <p className="mb-3 flex items-center gap-1.5 text-sm text-ink-2" role="status">
          <Dots />
          Listing the YAML files on {state.branch}
        </p>
      )}
      <Field label="YAML path" hint={candidates.length > 0 ? 'Pick a file above, or type a path. Any file name works.' : 'The path of the file in the repository, from its root. Any file name works.'}>
        <input value={path} autoComplete="off" spellCheck={false} onChange={(e) => setPath(e.target.value)} />
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <button type="submit" disabled={!path.trim() || act.busy}>
          {act.busy && <Dots />}
          {act.busy ? 'Checking' : 'Check'}
        </button>
        <button type="button" className="primary" disabled={!current || !found(current)} onClick={() => onContinue(path.trim())}>
          Continue
        </button>
      </div>
      <Diagnostics error={act.error && failure(act.error)} />
      {current?.shown && <Outcome path={path.trim()} branch={state.branch} check={current} />}
    </form>
  );
}

function Outcome({ path, branch, check }) {
  if (check.ok) {
    return (
      <p className="mt-3 flex items-center gap-2 text-ok" role="status">
        <Icon name="succeeded" />
        Found {path}, and it compiles.
      </p>
    );
  }
  return <Diagnostics error={{ message: found(check) ? `${path} does not compile.` : `There is no ${path} on ${branch}.`, diagnostics: check.diagnostics }} />;
}
