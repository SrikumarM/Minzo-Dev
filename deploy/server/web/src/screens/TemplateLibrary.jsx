// SPDX-License-Identifier: Apache-2.0
//
// TemplateLibrary (docs/templates.md): one template library. Files edits a working copy of the
// newest version in the code editor; Save adds every pending change as one version on top of the
// version that was read (409 when someone saved in between). Save draft keeps the pending changes in
// the server instead (PUT .../draft), for this user only, until Save or Discard edits removes them;
// the editor opens with them. History lists the versions with
// their changes and restores one; Tags names versions for pipelines to pin. Sync pushes the newest
// version to a folder of a git branch, or pulls that folder as a new version. Libraries are global
// (ADR 0031): the header shows the projects a library applies to, and Edit changes them. Without
// templates.edit everything is read-only.
import { useEffect, useRef, useState } from 'react';
import { GIT_KINDS } from '../lib/admin.js';
import { api } from '../lib/api.js';
import { everyPage } from '../lib/dashboard.js';
import { changes, fileDiffs, withChanges } from '../lib/templates.js';
import { groupRepos } from '../lib/wizard.js';
import { useAction, usePoll, useUnsaved } from '../hooks.js';
import { BranchSelect } from '../ui/BranchSelect.jsx';
import { CodeEditor } from '../ui/CodeEditor.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots, Waiting } from '../ui/Dots.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { FileTree } from '../ui/FileTree.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { H1 } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { DraftNote } from './PipelineEdit.jsx';
import { AppliesTo, templatesPath } from './Templates.jsx';

const TABS = [
  { id: 'files', label: 'Files' },
  { id: 'history', label: 'History' },
  { id: 'tags', label: 'Tags' },
];
const EMPTY = { number: 0, id: '', files: {} };

// version reads version number of the library at base; number 0 is a library without versions.
// files is left out of the JSON when a version has none.
const version = async (base, number) => {
  if (number === 0) return EMPTY;
  const v = await api(`${base}/versions/${number}`);
  return { ...v, files: v.files ?? {} };
};

export default function TemplateLibrary({ id, session }) {
  const base = `${templatesPath}/${id}`;
  const lib = usePoll(() => api(base), null, [base]);
  return (
    <Panel poll={lib} emptyText="">
      {(l) => (
        <Library session={session} base={base} l={l} reload={lib.reload} can={(perm) => session.can(perm)} />
      )}
    </Panel>
  );
}

function Library({ session, base, l, reload, can }) {
  const [tab, setTab] = useState('files');
  const [open, setOpen] = useState(null);
  const [work, setWork] = useState(null); // null: no edits since the draft or the head; else every file of the working copy
  // Edits stay on the version they started from, so Save is refused when somebody saved in between.
  const from = useRef(l.head);
  if (work === null) from.current = l.head;
  const head = usePoll(() => version(base, from.current), null, [base, from.current]);
  const [draft, setDraft] = useState(null); // the user's saved draft {base, changes, savedAt, changed}
  const [folders, setFolders] = useState([]); // folders made in the browser that hold no file yet
  const [dialog, setDialog] = useState(null); // {kind, ...}
  const toast = useToast();
  const drafting = useAction();
  const mayEdit = can('templates.edit');
  // A sync goes through a project's git connection, as trusted as editing its pipelines' YAML.
  const syncProjects = session.projects.filter((p) => session.can('pipelines.edit', p));
  const saved = head.data ? (draft ? withChanges(head.data.files, draft.changes) : head.data.files) : {};
  const files = work ?? saved;
  const pending = head.data ? changes(head.data.files, files) : {};
  const dirty = Object.keys(pending).length > 0;
  const unsaved = Object.keys(changes(saved, files)).length > 0;
  const paths = Object.keys(files).sort();
  const current = open && open in files ? open : paths[0];

  useEffect(() => setDraft((mayEdit && l.draft) || null), [l, mayEdit]);

  useUnsaved(unsaved);

  const edit = (next) => setWork(next);
  const discard = () => {
    setWork(null);
    setFolders([]);
  };
  // told keeps the edits, for a change that does not touch them; done drops them.
  const told = (text) => {
    toast(text);
    reload();
  };
  const done = (text) => {
    discard();
    told(text);
  };
  // The draft keeps the version the edits started from, so the server can tell a file somebody else
  // changed since.
  const saveDraft = async () => {
    const next = { base: draft?.base ?? head.data.id, changes: pending };
    const res = await drafting.run(() => api(`${base}/draft`, { method: 'PUT', body: next }));
    if (!res) return;
    setDraft({ ...next, savedAt: res.value.savedAt, changed: draft?.changed ?? [] });
    toast('Draft saved. Only you see it.');
  };

  return (
    <>
      <header className="mb-[22px] flex flex-wrap items-center gap-3.5">
        <a className="grid size-[38px] shrink-0 place-items-center rounded-full text-ink no-underline hover:bg-tint" href="/templates" aria-label="Back to Templates">
          <Glyph name="back" size={20} />
        </a>
        <div className="min-w-0 flex-[1_1_320px]">
          <h1 className={`${H1} break-words`}>{l.name}</h1>
          <p className="mt-1.5 flex flex-wrap gap-x-[22px] gap-y-1.5 text-sm text-ink-2">
            {l.description && <span>{l.description}</span>}
            <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
              Applies to <AppliesTo l={l} />
            </span>
            <span>
              {l.head > 0 ? (
                <>
                  Version <b className="text-ink">{l.head}</b> <span className="font-mono">{l.headId.slice(0, 8)}</span>, <Time iso={l.headAt} />
                </>
              ) : (
                'No versions yet'
              )}
            </span>
            {l.sync && (
              <span>
                Synced with{' '}
                <span className="font-mono text-ink">
                  {l.sync.repo}@{l.sync.branch}
                  {l.sync.folder ? `/${l.sync.folder}` : ''}
                </span>
                , <Time iso={l.sync.syncedAt} />
              </span>
            )}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {mayEdit && syncProjects.length > 0 && (
            <button type="button" onClick={() => setDialog({ kind: 'sync' })}>
              Sync
            </button>
          )}
          {mayEdit && (
            <button type="button" disabled={!dirty || !unsaved || drafting.busy} title="Keep your edits here without saving a version" onClick={saveDraft}>
              {drafting.busy && <Dots />}
              Save draft
            </button>
          )}
          {mayEdit && (
            <button type="button" className="primary" disabled={!dirty} onClick={() => setDialog({ kind: 'save' })}>
              Save
            </button>
          )}
        </div>
      </header>
      <div className="mb-3 empty:hidden">
        <Diagnostics error={drafting.error} />
        {draft && <DraftNote draft={draft} where="saved as a version" />}
        {draft?.changed.length > 0 && <p className="text-warn">{changedNote(draft)}</p>}
      </div>
      <Usage name={l.name} tags={l.tags} />
      <Tabs label="Library views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'files' && (
        <Panel poll={head}>
          {() => (
            <div className="grid items-start gap-4 min-[720px]:grid-cols-[264px_minmax(0,1fr)]">
              <div className="min-w-0">
                <div className="min-[720px]:max-h-[calc(calc(75vh/var(--zoom))+2.75rem)] min-[720px]:scroll-pt-9 min-[720px]:overflow-y-auto">
                  <FileTree
                    label={`Files of ${l.name}`}
                    files={files}
                    head={head.data.files}
                    folders={folders}
                    open={current}
                    onOpen={setOpen}
                    onChange={(next) => {
                      edit(next.files);
                      setFolders(next.folders);
                    }}
                    mayEdit={mayEdit}
                    storageKey={`ci.templates.${l.id}`}
                  />
                </div>
                {mayEdit && (dirty || draft) && (
                  <button type="button" className="text mt-2.5 ml-2" onClick={draft ? () => setDialog({ kind: 'discard' }) : discard}>
                    Discard edits
                  </button>
                )}
              </div>
              <section className="min-w-0" aria-label={current ? `File ${current}` : 'No file'}>
                {current ? (
                  <>
                    <h2 className="mb-2 flex min-h-9 items-center font-mono text-sm font-semibold break-all">{current}</h2>
                    <CodeEditor
                      key={current}
                      label={`YAML of ${current}`}
                      readOnly={!mayEdit}
                      value={files[current]}
                      onChange={(text) => edit({ ...files, [current]: text })}
                      onSave={() => mayEdit && dirty && setDialog({ kind: 'save' })}
                      onFormatError={(m) => toast(m)}
                      minHeight="calc(calc(75vh/var(--zoom)) - 2px)"
                    />
                    <p className="mt-1.5 text-xs text-ink-2">Shift+Alt+F formats the file, Ctrl+F searches, Ctrl+S saves the library.</p>
                  </>
                ) : (
                  <Empty>This library has no files yet.{mayEdit ? ' Choose New file in the Files column to add one.' : ''}</Empty>
                )}
              </section>
            </div>
          )}
        </Panel>
      )}
      {tab === 'history' && <History base={base} l={l} mayEdit={mayEdit} dirty={dirty} onRestore={(v) => setDialog({ kind: 'restore', v })} />}
      {tab === 'tags' && <Tags base={base} l={l} mayEdit={mayEdit} onChanged={reload} onAdd={() => setDialog({ kind: 'tag' })} />}

      {dialog?.kind === 'save' && (
        <SaveDialog
          base={base}
          head={head.data}
          pending={pending}
          warning={draft?.changed.length > 0 ? changedNote(draft) : ''}
          onClose={() => setDialog(null)}
          onSaved={(v) => {
            setDraft(null);
            done(`Saved version ${v.number}`);
          }}
        />
      )}
      {dialog?.kind === 'discard' && (
        <Confirm
          title="Discard your edits?"
          label="Discard edits"
          path={`${base}/draft`}
          text="Your changes to this library, with the saved draft, are removed and its files return to the newest version. This cannot be undone."
          onClose={(gone) => {
            setDialog(null);
            if (!gone) return;
            setDraft(null);
            discard();
          }}
        />
      )}
      {dialog?.kind === 'restore' && (
        <RestoreDialog base={base} headId={l.headId} v={dialog.v} onClose={() => setDialog(null)} onSaved={(v) => done(`Restored as version ${v.number}`)} />
      )}
      {dialog?.kind === 'tag' && <TagDialog base={base} l={l} onClose={() => setDialog(null)} onSaved={(t) => told(`Tag ${t.name} points at version ${t.version}`)} />}
      {dialog?.kind === 'sync' && <SyncDialog projects={syncProjects} base={base} l={l} dirty={dirty} onClose={() => setDialog(null)} onPushed={told} onPulled={done} />}
    </>
  );
}

const changedNote = (draft) => `Somebody changed ${draft.changed.join(', ')} after you started this draft. Saving it replaces their change.`;

// Usage shows the YAML that uses the library, pinned to its newest tag when it has one.
function Usage({ name, tags }) {
  const ref = tags?.length ? `refs/tags/${tags[tags.length - 1].name}` : 'main';
  const yaml = `resources:\n  repositories:\n    - repository: lib\n      type: library\n      name: ${name}\n      ref: ${ref}\n\nsteps:\n  - template: steps/build.yml@lib`;
  return (
    <details className="mb-4 rounded-ctl border border-rule bg-panel px-3.5 py-2.5">
      <summary className="cursor-pointer text-sm font-semibold">Use in a pipeline</summary>
      <pre className="mt-2 overflow-x-auto font-mono text-[12.5px] leading-5">{yaml}</pre>
      <p className="mt-1 text-xs text-ink-2">
        ref takes main (the newest version), a tag such as refs/tags/v1.0.0, or a version id. Pin production pipelines to a tag.
      </p>
    </details>
  );
}

function History({ base, l, mayEdit, dirty, onRestore }) {
  const list = usePoll(() => api(`${base}/versions`).then((d) => d.items), null, [base, l.headId]);
  const [shown, setShown] = useState(null);
  return (
    <Panel poll={list} empty={(d) => d.length === 0} emptyText="No versions yet. Save files to make version 1.">
      {(d) => (
        <>
          <Table label="Versions" head={['Version', 'Message', 'Author', 'When', '']}>
            {d.map((v) => (
              <tr key={v.number}>
                <td className="whitespace-nowrap tabular-nums">
                  <b>{v.number}</b> <span className="font-mono text-[12px] text-ink-2">{v.id.slice(0, 8)}</span>
                  {(l.tags ?? []).filter((t) => t.version === v.number).map((t) => (
                    <span key={t.name} className="ml-1.5 rounded-chip bg-tint px-1.5 py-0.5 text-xs">
                      {t.name}
                    </span>
                  ))}
                </td>
                <td className="[overflow-wrap:anywhere]">{v.message}</td>
                <td>{v.author}</td>
                <td>
                  <Time iso={v.createdAt} />
                </td>
                <td className="text-right whitespace-nowrap">
                  <button type="button" className="text" aria-expanded={shown === v.number} onClick={() => setShown(shown === v.number ? null : v.number)}>
                    {shown === v.number ? 'Hide changes' : 'Changes'}
                  </button>
                  {mayEdit && v.number !== l.head && (
                    <button type="button" className="text ml-2" disabled={dirty} title={dirty ? 'Save or discard your edits first' : undefined} onClick={() => onRestore(v)}>
                      Restore
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </Table>
          {shown && <Changes base={base} number={shown} />}
        </>
      )}
    </Panel>
  );
}

// Changes shows what version number changed against the version before it.
function Changes({ base, number }) {
  const diff = usePoll(
    async () => {
      const [after, before] = await Promise.all([version(base, number), version(base, number - 1)]);
      return fileDiffs(before.files, after.files);
    },
    null,
    [base, number],
  );
  return (
    <Panel title={`Changes in version ${number}`} poll={diff} empty={(d) => d.length === 0} emptyText="No file changed." className="mt-5">
      {(d) =>
        d.map((f) => (
          <section key={f.path} className="mb-4" aria-label={`Changes to ${f.path}`}>
            <h3 className="mb-1 font-mono text-sm font-semibold break-all">
              {f.path} <span className="font-sans text-xs font-normal text-ink-2">{f.status}</span>
            </h3>
            <pre className="overflow-x-auto rounded-ctl border border-rule bg-panel py-1 font-mono text-[12.5px] leading-5">
              {f.lines.map((x, i) => (
                <div key={i} className={x.op === '+' ? 'bg-ok-tint text-ok' : x.op === '-' ? 'bg-bad-tint text-bad' : 'text-ink-2'}>
                  {`${x.op} ${x.text}`}
                </div>
              ))}
            </pre>
          </section>
        ))
      }
    </Panel>
  );
}

function Tags({ base, l, mayEdit, onChanged, onAdd }) {
  const [deleting, setDeleting] = useState(null);
  const toast = useToast();
  const tags = l.tags ?? [];
  return (
    <>
      {mayEdit && l.head > 0 && (
        <div className="mb-3">
          <button type="button" onClick={onAdd}>
            Add tag
          </button>
        </div>
      )}
      {tags.length === 0 ? (
        <Empty>No tags. A tag such as v1.0.0 names a version, so production pipelines can pin it.</Empty>
      ) : (
        <Table label="Tags" head={['Tag', 'Version', 'Pin with', '']}>
          {tags.map((t) => (
            <tr key={t.name}>
              <td className="font-semibold">{t.name}</td>
              <td className="tabular-nums">
                {t.version} <span className="font-mono text-[12px] text-ink-2">{t.id.slice(0, 8)}</span>
              </td>
              <td className="font-mono text-[12.5px]">ref: refs/tags/{t.name}</td>
              <td className="text-right">
                {mayEdit && (
                  <button type="button" className="text" aria-label={`Delete tag ${t.name}`} onClick={() => setDeleting(t)}>
                    Delete
                  </button>
                )}
              </td>
            </tr>
          ))}
        </Table>
      )}
      {deleting && (
        <Confirm
          title={`Delete tag ${deleting.name}?`}
          label="Delete tag"
          path={`${base}/tags/${encodeURIComponent(deleting.name)}`}
          text={`Pipelines that pin refs/tags/${deleting.name} fail to compile on their next run.`}
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast(`Tag ${deleting.name} deleted`);
              onChanged();
            }
          }}
        />
      )}
    </>
  );
}

function SaveDialog({ base, head, pending, warning, onClose, onSaved }) {
  const paths = Object.keys(pending).sort();
  const [message, setMessage] = useState(`Update ${paths.join(', ')}`.slice(0, 2000));
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(`${base}/versions`, { method: 'POST', body: { base: head.id, changes: pending, message } }));
    if (res) {
      onSaved(res.value);
      onClose();
    }
  };
  return (
    <Dialog title="Save a new version" onClose={onClose} onSubmit={submit} submitLabel="Save version" busy={act.busy} error={act.error}>
      <ul className="mb-3.5 font-mono text-[12.5px]">
        {paths.map((p) => (
          <li key={p} className="break-all">
            {pending[p] === null ? 'deleted' : p in head.files ? 'changed' : 'added'} {p}
          </li>
        ))}
      </ul>
      {warning && <p className="mb-3.5 text-warn">{warning}</p>}
      <Field label="Message">
        <textarea required rows={3} maxLength={2000} value={message} onChange={(e) => setMessage(e.target.value)} />
      </Field>
    </Dialog>
  );
}

function RestoreDialog({ base, headId, v, onClose, onSaved }) {
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(`${base}/versions`, { method: 'POST', body: { base: headId, restore: v.number } }));
    if (res) {
      onSaved(res.value);
      onClose();
    }
  };
  return (
    <Dialog size="sm" title={`Restore version ${v.number}?`} onClose={onClose} onSubmit={submit} submitLabel="Restore" busy={act.busy} error={act.error}>
      <p>The files of version {v.number} become a new version. Every version stays in the history.</p>
    </Dialog>
  );
}

function TagDialog({ base, l, onClose, onSaved }) {
  const [name, setName] = useState('');
  const [number, setNumber] = useState(String(l.head));
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(`${base}/tags/${encodeURIComponent(name.trim())}`, { method: 'PUT', body: { version: Number(number) } }));
    if (res) {
      onSaved(res.value);
      onClose();
    }
  };
  return (
    <Dialog title="Add tag" onClose={onClose} onSubmit={submit} submitLabel="Save tag" busy={act.busy} error={act.error}>
      <Field label="Tag" hint="Such as v1.0.0. An existing tag moves to the version.">
        <input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Version">
        <input required type="number" min={1} max={l.head} value={number} onChange={(e) => setNumber(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// SyncDialog pushes the newest version to, or pulls a new version from, a folder of a git branch,
// through a git connection of a project: a library has no project, so the dialog asks for one.
function SyncDialog({ projects, base, l: lib, dirty, onClose, onPushed, onPulled }) {
  // The last sync's place only when the caller may sync through its project.
  const l = lib.sync && !projects.includes(lib.sync.project) ? { ...lib, sync: null } : lib;
  const conns = usePoll(() => everyPage('/api/connections'), null, []);
  const [form, setForm] = useState({
    project: l.sync?.project ?? '',
    connection: l.sync?.connection ?? '',
    repo: l.sync?.repo ?? '',
    branch: l.sync?.branch || 'main',
    folder: l.sync?.folder ?? '',
    direction: 'push',
    message: '',
  });
  const [repos, setRepos] = useState([]); // groupRepos of every repository the connection lists
  const [branchList, setBranchList] = useState(null); // {branches, defaultBranch, truncated} | null while loading or before a repo
  const [group, setGroup] = useState(() => (l.sync?.repo ?? '').replace(/\/[^/]*$/, ''));
  // The branch's folders that hold YAML files; a pull picks one of them, a push may also name a new one.
  const [found, setFound] = useState({ state: 'idle', folders: [] });
  const [pullFolder, setPullFolder] = useState(l.sync ? l.sync.folder : null); // null: none chosen; '' is the root
  const [folderOpen, setFolderOpen] = useState(false); // push: the inline folder-suggestion list is showing
  const act = useAction();
  const set = (patch) => setForm({ ...form, ...patch });
  const project = form.project;
  const options = (conns.data?.items ?? [])
    .filter((c) => c.project === project && GIT_KINDS.includes(c.kind))
    .map((c) => ({ value: c.name, label: `${c.name} (${c.kind})` }));
  const conn = (conns.data?.items ?? []).find((c) => c.project === project && c.name === form.connection);

  // Every repository, picked by project then name, when the caller may list them; a connection
  // that cannot list them, a list cut at the server's limit, or a caller who may not, types the path.
  useEffect(() => {
    setRepos([]);
    if (!conn) return undefined;
    let live = true;
    api(`/api/connections/${conn.id}/repositories?all=true`)
      .then((d) => live && setRepos(d.truncated ? [] : groupRepos(d.items)))
      .catch(() => live && setRepos([]));
    return () => {
      live = false;
    };
  }, [conn?.id]);

  // The branch is chosen from the repository's live branches (R7), through a route gated like the
  // sync itself; an unreachable or unlistable host leaves the stored branch as the only option. The
  // push can only commit to an existing branch (the server resolves its head), so there is no
  // free-text entry and no new-branch option here (TD-144).
  useEffect(() => {
    if (!form.connection || !form.repo.trim()) {
      setBranchList(null);
      return undefined;
    }
    let live = true;
    setBranchList(null);
    api(`${base}/branches`, { method: 'POST', body: { project, connection: form.connection, repo: form.repo.trim() } })
      .then((d) => live && setBranchList(d))
      .catch(() => live && setBranchList({ branches: [], defaultBranch: '', truncated: false }));
    return () => {
      live = false;
    };
  }, [project, form.connection, form.repo]);

  // Refetch the folders when the branch changes, after typing pauses.
  const target = form.connection && form.repo.trim() && form.branch.trim() ? [project, form.connection, form.repo.trim(), form.branch.trim()] : null;
  useEffect(() => {
    setFound({ state: target ? 'loading' : 'idle', folders: [] });
    if (!target) return undefined;
    let live = true;
    const timer = setTimeout(() => {
      const [p, connection, repo, branch] = target;
      api(`${base}/folders`, { method: 'POST', body: { project: p, connection, repo, branch } })
        .then((d) => {
          if (!live) return;
          setFound({ state: 'ready', folders: d.folders });
          setPullFolder((f) => (d.folders.some((x) => x.path === f) ? f : null));
        })
        .catch((e) => live && setFound({ state: 'error', folders: [], error: e.message }));
    }, 400);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [target?.join('|')]);

  const push = form.direction === 'push';
  const files = (n) => `${n} ${n === 1 ? 'file' : 'files'}`;
  const pullReady = found.state === 'ready' && pullFolder !== null;
  const submit = async () => {
    const body = { project, connection: form.connection, repo: form.repo, branch: form.branch, folder: push ? form.folder : pullFolder };
    if (push && form.message.trim()) body.message = form.message.trim();
    const res = await act.run(() => api(`${base}/${form.direction}`, { method: 'POST', body }));
    if (!res) return;
    const r = res.value;
    const where = `${form.repo}@${form.branch}`;
    (push ? onPushed : onPulled)(
      push
        ? r.unchanged
          ? `${where} already holds version ${r.version}`
          : `Pushed version ${r.version} to ${where} as ${r.commit.slice(0, 8)}`
        : r.unchanged
          ? `${where} matches version ${r.version}; nothing to pull`
          : `Pulled ${where} as version ${r.version}`,
    );
    onClose();
  };
  return (
    <Dialog
      title={`Sync ${l.name} with git`}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={push ? 'Push to git' : 'Pull from git'}
      submitDisabled={!form.connection || !form.repo.trim() || (push && l.head === 0) || (!push && (dirty || !pullReady))}
      busy={act.busy}
      error={act.error}
    >
      <fieldset className="mb-3.5 flex flex-wrap gap-x-5 gap-y-2">
        <legend className="mb-1.5 text-sm font-semibold">Direction</legend>
        <label className="flex items-center gap-2">
          <input type="radio" name="direction" checked={push} onChange={() => set({ direction: 'push' })} />
          Push the newest version to git
        </label>
        <label className="flex items-center gap-2">
          <input type="radio" name="direction" checked={!push} onChange={() => set({ direction: 'pull' })} />
          Pull from git as a new version
        </label>
      </fieldset>
      <div className="mb-3.5">
        <Select
          label="Project of the connection"
          value={project}
          options={projects.map((p) => ({ value: p, label: p }))}
          onChange={(v) => setForm({ ...form, project: v, connection: '', repo: '' })}
        />
      </div>
      {!project ? null : conns.data && options.length === 0 ? (
        <p className="mb-3.5 text-ink-2">{project} has no git connection you can see. Add one under Connections.</p>
      ) : (
        <div className="mb-3.5">
          <Select label="Connection" value={form.connection} options={options} onChange={(v) => set({ connection: v })} />
        </div>
      )}
      {repos.length > 0 ? (
        <div className="mb-3.5 grid gap-x-3 sm:grid-cols-2">
          <Select
            label="Project"
            value={group}
            options={repos.map((t) => ({ value: t.group, label: t.group || '(top level)' }))}
            onChange={(v) => {
              setGroup(v);
              set({ repo: '' });
            }}
          />
          <Select
            label="Repository"
            value={form.repo}
            options={(repos.find((t) => t.group === group)?.items ?? []).map((r) => ({ value: r.path, label: r.name }))}
            onChange={(v) => set({ repo: v })}
          />
        </div>
      ) : (
        <Field label="Repository" hint="Its path on the host, such as platform/ci-templates.">
          <input required className="font-mono" value={form.repo} onChange={(e) => set({ repo: e.target.value })} />
        </Field>
      )}
      {branchList === null ? (
        <Field label="Branch" hint={form.connection && form.repo.trim() ? <Waiting>Loading branches</Waiting> : 'Choose a connection and repository first.'}>
          <select disabled aria-label="Branch">
            <option>{form.connection && form.repo.trim() ? 'Loading branches' : '—'}</option>
          </select>
        </Field>
      ) : (
        <BranchSelect value={form.branch} branches={branchList.branches} truncated={branchList.truncated} onChange={(b) => set({ branch: b })} />
      )}
      {push ? (
        <Field label="Folder" hint="An existing folder or a new one. Leave empty for the root.">
          <div className="relative">
            <input
              className="font-mono"
              value={form.folder}
              placeholder="ci"
              autoComplete="off"
              onChange={(e) => {
                set({ folder: e.target.value });
                setFolderOpen(true);
              }}
              onFocus={() => setFolderOpen(true)}
              onBlur={() => setFolderOpen(false)}
            />
            {folderOpen &&
              (() => {
                const q = form.folder.trim().toLowerCase();
                const hits = found.folders.filter((f) => f.path && f.path.toLowerCase().includes(q));
                return hits.length ? (
                  <ul className="mt-1 max-h-44 overflow-y-auto rounded-ctl border border-edge bg-panel p-1" role="listbox" aria-label="Existing folders">
                    {hits.map((f) => (
                      <li key={f.path}>
                        <button
                          type="button"
                          className="flex w-full items-center justify-between gap-2 rounded-chip px-2.5 py-1.5 text-left font-mono text-sm hover:bg-tint"
                          onMouseDown={(e) => e.preventDefault()} // keep focus so the click lands before blur
                          onClick={() => {
                            set({ folder: f.path });
                            setFolderOpen(false);
                          }}
                        >
                          <span className="break-all">{f.path}</span>
                          <span className="shrink-0 font-sans text-ink-2">{files(f.files)}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : null;
              })()}
          </div>
        </Field>
      ) : found.state === 'ready' && found.folders.length > 0 ? (
        <div className="mb-3.5">
          <Select
            label="Folder"
            value={pullFolder === null ? '' : pullFolder || '/'}
            options={found.folders.map((f) => ({ value: f.path || '/', label: `${f.path || '(repository root)'} (${files(f.files)})` }))}
            onChange={(v) => setPullFolder(v === '/' ? '' : v)}
          />
        </div>
      ) : (
        <Field
          label="Folder"
          hint={
            found.state === 'loading'
              ? <Waiting>Loading the folders on this branch</Waiting>
              : found.state === 'ready'
                ? 'No .yml or .yaml files on this branch'
                : found.state === 'error'
                  ? found.error
                  : 'Pick where to read from first.'
          }
        >
          <input className="font-mono" disabled aria-busy={found.state === 'loading'} value="" placeholder="Folder" />
        </Field>
      )}
      {push ? (
        <>
          <Field label="Commit message" hint={`Default: Templates ${l.name} version ${l.head}: <its message>`}>
            <input maxLength={2000} value={form.message} onChange={(e) => set({ message: e.target.value })} />
          </Field>
          <p className="text-sm text-ink-2">
            Commits as you with the connection's token. The folder's .yml and .yaml files then match the library: files it no longer has are deleted, other files stay. At the repository root nothing is deleted.
          </p>
        </>
      ) : (
        <p className="text-sm text-ink-2">{dirty ? 'Save or discard your edits first.' : "Every .yml and .yaml file under the folder becomes the library's next version when they differ."}</p>
      )}
    </Dialog>
  );
}
