// SPDX-License-Identifier: Apache-2.0
//
// PipelineEdit: the pipeline's YAML file at the head of a branch, edited in the code editor and
// committed to the repository as the user (GET and PUT /api/projects/{p}/pipelines/{id}/yaml).
// Validate compiles the text as a run would and marks the diagnostics on their lines; Format
// re-prints it; Save (or Ctrl+S) asks for a commit message and pushes one commit on top of the head
// that was read, so a newer push on the host is never overwritten (409). Settings is the name, YAML
// path and default branch dialog. Without pipelines.edit the file is read-only.
// Props: see the route table in app.jsx.
import { useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { projectPath } from '../lib/router.js';
import { failure } from '../lib/wizard.js';
import { useAction, usePoll } from '../hooks.js';
import { CodeEditor } from '../ui/CodeEditor.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { H1 } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { useToast } from '../ui/Toast.jsx';
import { EditPipeline, pipelinesOf } from './Pipelines.jsx';
import { BranchPicker } from './wizard/parts.jsx';
import { PolicyPanel } from './Retention.jsx';

export default function PipelineEdit({ project, id, session }) {
  const list = usePoll(() => pipelinesOf(project), null, [project, id]);
  const p = list.data?.find((x) => x.id === id);
  return (
    <Panel plain poll={list} empty={() => !p} emptyText={`No pipeline ${id} in ${project}. Pick one from Pipelines.`}>
      {() => <Editor project={project} p={p} session={session} mayEdit={session.can('pipelines.edit', project)} onSaved={list.reload} />}
    </Panel>
  );
}

function Editor({ project, p, session, mayEdit, onSaved }) {
  const base = `/api/projects/${encodeURIComponent(project)}`;
  const [branch, setBranch] = useState(p.defaultBranch);
  const file = usePoll(() => api(`${base}/pipelines/${p.id}/yaml?branch=${encodeURIComponent(branch)}`), null, [p.id, p.yamlPath, branch]);
  const [edited, setEdited] = useState(null); // null: the file as read; kept across a branch change
  const [check, setCheck] = useState(null); // {ok, diagnostics}
  const [saving, setSaving] = useState(false);
  const [settings, setSettings] = useState(false);
  const [retention, setRetention] = useState(false);
  const validate = useAction();
  const toast = useToast();
  const editor = useRef(null);
  const original = file.data?.yaml ?? '';
  const text = edited ?? original;
  const dirty = edited !== null && edited !== original;

  // Leaving with unsaved edits asks first.
  useEffect(() => {
    if (!dirty) return undefined;
    const stop = (e) => e.preventDefault();
    window.addEventListener('beforeunload', stop);
    return () => window.removeEventListener('beforeunload', stop);
  }, [dirty]);

  const runCheck = async () => {
    const res = await validate.run(() => api(`${base}/pipeline-checks`, { method: 'POST', body: { yaml: text, connection: p.connection } }));
    if (res) setCheck(res.value);
  };
  const change = (v) => {
    setEdited(v);
    setCheck(null);
  };

  return (
    <>
      <header className="mb-[22px] flex flex-wrap items-center gap-3.5">
        <a className="grid size-[38px] shrink-0 place-items-center rounded-full text-ink no-underline hover:bg-tint" href={projectPath(project, `/pipelines/${p.id}`)} aria-label={`Back to ${p.name}`}>
          <Glyph name="back" size={20} />
        </a>
        <div className="min-w-0 flex-[1_1_320px]">
          <h1 className={`${H1} break-words`}>{p.name}</h1>
          <p className="mt-1.5 flex flex-wrap gap-x-[22px] gap-y-1.5 text-sm text-ink-2">
            <span className="min-w-0 break-all font-mono text-ink">{p.repo}</span>
            <span className="min-w-0 break-all">
              YAML path <b className="font-mono font-semibold text-ink">{p.yamlPath}</b>
            </span>
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {mayEdit && (
            <button type="button" onClick={() => setSettings(true)}>
              Settings
            </button>
          )}
          {session.can('retention.view', project) && (
            <button type="button" onClick={() => setRetention(true)}>
              Retention
            </button>
          )}
          {mayEdit && (
            <button type="button" disabled={!file.data} onClick={() => editor.current?.format()} title="Shift+Alt+F">
              Format
            </button>
          )}
          <button type="button" disabled={validate.busy || !file.data} onClick={runCheck}>
            Validate
          </button>
          {mayEdit && (
            <button type="button" className="primary" disabled={!dirty || !file.data} onClick={() => setSaving(true)}>
              Save
            </button>
          )}
        </div>
      </header>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="w-[260px] max-w-full">
          <BranchPicker project={project} state={{ connection: p.connection, repo: p.repo, branch }} onPick={setBranch} />
        </div>
        {dirty && (
          <button type="button" className="text mb-1" onClick={() => change(null)}>
            Discard edits
          </button>
        )}
      </div>
      {/* The result of Validate sits under the buttons, above the editor, where it is seen. */}
      <div className="mb-3 empty:hidden">
        <Diagnostics error={validate.error && failure(validate.error)} />
        {check &&
          (check.ok ? (
            <p className="flex items-center gap-2 text-ok" role="status">
              <Icon name="succeeded" />
              The YAML compiles.
            </p>
          ) : (
            <Diagnostics error={{ message: 'The YAML does not compile.', diagnostics: check.diagnostics }} />
          ))}
      </div>
      <Panel poll={file}>
        {(f) => (
          <>
            {!f.exists && (
              <p className="mb-2 text-sm text-ink-2">
                {p.yamlPath} is not on {f.branch} yet. {mayEdit ? 'Save creates it.' : ''}
              </p>
            )}
            <CodeEditor
              ref={editor}
              label={`YAML of ${p.yamlPath}`}
              readOnly={!mayEdit}
              value={text}
              onChange={change}
              diagnostics={check && !check.ok ? check.diagnostics.filter((d) => !String(d.file).includes('@')) : null}
              onSave={() => mayEdit && dirty && setSaving(true)}
              onFormatError={(m) => toast(m)}
            />
          </>
        )}
      </Panel>
      {saving && (
        <Commit
          base={`${base}/pipelines/${p.id}/yaml`}
          path={p.yamlPath}
          repo={p.repo}
          branch={file.data.branch}
          commit={file.data.commit}
          yaml={text}
          onClose={() => setSaving(false)}
          onDone={() => {
            setEdited(null);
            file.reload();
          }}
        />
      )}
      {settings && <EditPipeline project={project} pipeline={p} onClose={() => setSettings(false)} onSaved={onSaved} />}
      {retention && (
        <Dialog title={`Retention of ${p.name}`} size="lg" onClose={() => setRetention(false)}>
          <PolicyPanel
            title="Retention"
            base={`${base}/pipelines/${p.id}/retention`}
            canEdit={session.can('retention.edit', project)}
            clearable
            intro={`Overrides the policy of ${project} for this pipeline. Leave a field empty to inherit it. 0 means no limit.`}
          />
        </Dialog>
      )}
    </>
  );
}

// Commit asks for the message and commits the text on top of the head the editor read.
function Commit({ base, path, repo, branch, commit, yaml, onClose, onDone }) {
  const [message, setMessage] = useState(`Update ${path}`);
  const act = useAction();
  const toast = useToast();
  const submit = async () => {
    const res = await act.run(() => api(base, { method: 'PUT', body: { branch, commit, yaml, message } }));
    if (!res) return;
    toast(`Committed ${res.value.commit.slice(0, 8)} to ${branch}`);
    onDone();
    onClose();
  };
  return (
    <Dialog title={`Save ${path}`} onClose={onClose} onSubmit={submit} submitLabel="Commit" busy={act.busy} error={act.error}>
      <p className="mb-3.5">
        Commits to <b>{branch}</b> of <span className="font-mono">{repo}</span> as you. A push to the branch starts the runs its triggers ask for.
      </p>
      <Field label="Commit message">
        <textarea required rows={3} maxLength={2000} value={message} onChange={(e) => setMessage(e.target.value)} />
      </Field>
    </Dialog>
  );
}
