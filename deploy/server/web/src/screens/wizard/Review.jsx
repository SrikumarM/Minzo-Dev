// SPDX-License-Identifier: Apache-2.0
//
// Step 4, Review: the YAML (read-only with line numbers, or an editor whose edits stay in this
// browser), the pipeline's name, folder, YAML path and branch, and one status line about the file
// at the branch head. The server never writes to the repository: the user commits the file.
import { useEffect, useState } from 'react';
import { api } from '../../lib/api.js';
import { projectPath } from '../../lib/router.js';
import { DEFAULT_PATH, checkKey, defaultName, downloadName, editKey, failure, found, fresh, loadEdit, nameError, numbered, saveAndRunAllowed, saveEdit, statusLine } from '../../lib/wizard.js';
import { navigate, useAction, usePoll } from '../../hooks.js';
import { CopyButton } from '../../ui/Copy.jsx';
import { Diagnostics } from '../../ui/Diagnostics.jsx';
import { Dots } from '../../ui/Dots.jsx';
import { Field } from '../../ui/Field.jsx';
import { FolderPicker } from '../../ui/FolderPicker.jsx';
import { Icon } from '../../ui/Icon.jsx';
import { Panel } from '../../ui/Panel.jsx';
import { useToast } from '../../ui/Toast.jsx';
import { BranchPicker } from './parts.jsx';

const TONE_LAMP = { ok: 'succeeded', bad: 'failed', idle: 'queued' };

export default function Review({ project, state, pipelines, mayQueue, onBranch }) {
  const base = `/api/projects/${encodeURIComponent(project)}`;
  const existing = state.template === 'existing';
  const [path, setPath] = useState(existing ? state.path : DEFAULT_PATH);
  const [name, setName] = useState(() => defaultName(state.repo));
  const [folder, setFolder] = useState(state.folder || '');
  const key = editKey(project, state.template, existing ? state.path : DEFAULT_PATH);
  const [edited, setEdited] = useState(() => loadEdit(key));
  const [editing, setEditing] = useState(false);
  const [yamlCheck, setYamlCheck] = useState(null); // {ok, diagnostics}
  const [check, setCheck] = useState(null); // {key, ...answer of the file check}
  const checking = useAction();
  const yamlCall = useAction();
  const saving = useAction();
  const toast = useToast();

  // The starter's text, read once; an existing file's text comes with its check.
  const starter = usePoll(() => (existing ? null : api(`/api/starters/${encodeURIComponent(state.template)}`)), null, [state.template]);

  const checkKeyNow = checkKey(state.connection, state.repo, state.branch, path.trim());
  const runCheck = async () => {
    const at = path.trim();
    const k = checkKey(state.connection, state.repo, state.branch, at);
    const res = await checking.run(() => api(`${base}/pipeline-checks`, { method: 'POST', body: { connection: state.connection, repo: state.repo, branch: state.branch, yamlPath: at } }));
    if (res) setCheck({ ...res.value, key: k });
  };
  // An existing file is read when the step opens, so its text and its status are there.
  useEffect(() => {
    if (existing) runCheck();
  }, []);

  const original = existing ? (check?.content ?? '') : (starter.data?.content ?? '');
  const text = edited ?? original;
  const edit = (v) => {
    setEdited(v);
    saveEdit(key, v);
    setYamlCheck(null);
  };
  const reset = () => edit(null);

  const current = fresh(check, checkKeyNow);
  const status = checking.busy ? { tone: 'idle', text: 'Checking the branch head' } : statusLine({ template: state.template, repo: state.repo, branch: state.branch, path: path.trim(), check: current });
  const runnable = saveAndRunAllowed(check, checkKeyNow, mayQueue);
  const bad = nameError(name);

  const checkYaml = async () => {
    const res = await yamlCall.run(() => api(`${base}/pipeline-checks`, { method: 'POST', body: { yaml: text, connection: state.connection } }));
    if (res) setYamlCheck(res.value);
  };

  const save = async (andRun) => {
    const res = await saving.run(() =>
      api(`${base}/pipelines`, { method: 'POST', body: { name: name.trim(), connection: state.connection, repo: state.repo, defaultBranch: state.branch, yamlPath: path.trim(), folder } }),
      andRun ? 'run' : 'save',
    );
    if (!res) return;
    const to = projectPath(project, `/pipelines/${res.value.id}`);
    if (!andRun) return navigate(to);
    try {
      const run = await api(`${base}/pipelines/${res.value.id}/runs`, { method: 'POST', body: { branch: state.branch, parameters: {}, variables: {} } });
      navigate(`/runs/${run.id}`);
    } catch (err) {
      toast(`Saved ${name.trim()}, but its run was not queued. ${err.message}`);
      navigate(to);
    }
  };
  const taken = saving.error?.status === 409;

  return (
    <div className="grid items-start gap-x-10 gap-y-8 lg:grid-cols-[minmax(0,1fr)_340px]">
      <section aria-label="Pipeline YAML" className="min-w-0">
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <CopyButton text={text} label="Copy YAML" />
          <button type="button" onClick={() => download(text, downloadName(path.trim()))}>
            Download
          </button>
          <button type="button" aria-pressed={editing} onClick={() => setEditing(!editing)}>
            {editing ? 'Done editing' : 'Edit'}
          </button>
          <button type="button" disabled={yamlCall.busy} onClick={checkYaml}>
            {yamlCall.busy && <Dots />}
            Check YAML
          </button>
          {edited !== null && (
            <button type="button" className="text" onClick={reset}>
              Discard edits
            </button>
          )}
        </div>
        <Panel poll={existing ? undefined : starter}>
          {() => (editing ? <textarea aria-label="YAML" spellCheck={false} wrap="off" className="min-h-[360px] font-mono text-[12.5px] leading-5 max-sm:min-h-[300px]" value={text} onChange={(e) => edit(e.target.value)} /> : <Lines text={text} />)}
        </Panel>
        {check?.truncated && <p className="mt-2 text-sm text-ink-2">The file is longer than 256 KiB, so only its start is shown.</p>}
        <p className="mt-2 text-sm text-ink-2">Edits stay in this browser. Commit the file to your repository yourself.</p>
        <Diagnostics error={yamlCall.error && failure(yamlCall.error)} />
        {yamlCheck &&
          (yamlCheck.ok ? (
            <p className="mt-3 flex items-center gap-2 text-ok" role="status">
              <Icon name="succeeded" />
              The YAML compiles.
            </p>
          ) : (
            <Diagnostics error={{ message: 'The YAML does not compile.', diagnostics: yamlCheck.diagnostics }} />
          ))}
      </section>

      <form
        className="min-w-0"
        onSubmit={(e) => {
          e.preventDefault();
          if (!bad && !saving.busy) save(false);
        }}
      >
        <Field label="Name" hint="One to 100 characters. Names ignore case.">
          <input value={name} maxLength={100} aria-invalid={taken || undefined} onChange={(e) => setName(e.target.value)} />
        </Field>
        {taken && (
          <p className="-mt-2 mb-3.5 text-sm text-bad" role="alert">
            {saving.error.message}
          </p>
        )}
        <FolderPicker project={project} value={state.folder || ''} onChange={setFolder} pipelines={pipelines} />
        <Field label="YAML path" hint={existing ? 'The file to run, from the root of the repository.' : 'Where you will commit the file.'}>
          <input value={path} autoComplete="off" spellCheck={false} onChange={(e) => setPath(e.target.value)} />
        </Field>
        <BranchPicker project={project} state={state} onPick={onBranch} />

        <p className={`mb-2 flex items-start gap-2 ${status.tone === 'ok' ? 'text-ok' : status.tone === 'bad' ? 'text-bad' : 'text-ink-2'}`} role="status">
          <span className="mt-0.5">
            {checking.busy ? <Dots /> : <Icon name={TONE_LAMP[status.tone]} />}
          </span>
          <span className="min-w-0 [overflow-wrap:anywhere]">{status.text}</span>
        </p>
        <button type="button" disabled={checking.busy || !path.trim()} onClick={runCheck}>
          Check again
        </button>
        <Diagnostics error={checking.error && failure(checking.error)} />
        {current && !current.ok && current.diagnostics?.length > 0 && <Diagnostics error={{ message: found(current) ? 'The file does not compile.' : 'The file is not on the branch.', diagnostics: current.diagnostics }} />}

        <div className="mt-6 flex flex-wrap gap-2 max-sm:flex-col">
          {mayQueue && (
            <button type="button" className={runnable ? 'primary' : undefined} disabled={!runnable || !!bad || saving.busy} aria-describedby="run-hint" onClick={() => save(true)}>
              {saving.busy === 'run' && <Dots />}
              Save and run
            </button>
          )}
          <button type="submit" className={mayQueue && runnable ? undefined : 'primary'} disabled={!!bad || saving.busy}>
            {saving.busy === 'save' && <Dots />}
            Save
          </button>
        </div>
        {mayQueue && !runnable && (
          <p id="run-hint" className="mt-2 text-sm text-ink-2">
            Save and run needs the file to exist and compile at the head of the branch. Commit it, then check again.
          </p>
        )}
        {bad && <p className="mt-2 text-sm text-bad">{bad}</p>}
        {!taken && <Diagnostics error={saving.error} />}
      </form>
    </div>
  );
}

// Lines: the YAML read-only with line numbers; the numbers are not part of a selection.
function Lines({ text }) {
  return (
    <pre tabIndex={0} aria-label="YAML" className="max-h-[calc(70vh/var(--zoom))] min-h-24 overflow-auto rounded-ctl border border-edge bg-panel py-2 leading-5 max-sm:max-h-[calc(55vh/var(--zoom))]">
      <code className="block w-max min-w-full">
        {numbered(text).map((l) => (
          <span key={l.n} className="flex">
            <span aria-hidden="true" className="sticky left-0 w-11 shrink-0 bg-panel pr-3 text-right text-ink-2 select-none tabular-nums">
              {l.n}
            </span>
            <span className="pr-4 whitespace-pre">{l.text || ' '}</span>
          </span>
        ))}
      </code>
    </pre>
  );
}

function download(text, name) {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/yaml' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
