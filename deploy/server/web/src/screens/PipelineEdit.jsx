// SPDX-License-Identifier: Apache-2.0
//
// PipelineEdit: the pipeline's YAML file at the head of a branch, edited in the code editor and
// committed to the repository as the user (GET and PUT /api/projects/{p}/pipelines/{id}/yaml).
// Validate compiles the text as a run would and marks the diagnostics on their lines; Format
// re-prints it; Save (or Ctrl+S) asks for a commit message and pushes one commit on top of the head
// that was read, so a newer push on the host is never overwritten (409). Save draft keeps the edits in
// the server instead (PUT .../draft), for this user only, until a commit or Discard edits removes
// them; the editor opens with them. Settings is the name, YAML path and default branch dialog. Without
// pipelines.edit the file is read-only.
// Props: see the route table in app.jsx.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { outline } from '../lib/outline.js';
import { cssRect } from '../lib/place.js';
import { projectPath } from '../lib/router.js';
import { failure } from '../lib/wizard.js';
import { useAction, usePoll } from '../hooks.js';
import { CodeEditor } from '../ui/CodeEditor.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { H1 } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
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
  const [edited, setEdited] = useState(null); // null: the draft, else the file as read; kept across a branch change
  const [draft, setDraft] = useState(null); // the user's saved draft {branch, commit, yaml, savedAt, changed}
  const [check, setCheck] = useState(null); // {ok, diagnostics, graph}
  const [graph, setGraph] = useState(null); // last good stage/job DAG, kept when a later edit fails
  const [graphStale, setGraphStale] = useState(false);
  const [templates, setTemplates] = useState({}); // the parameters of each template called, by reference
  const [saving, setSaving] = useState(false);
  const [settings, setSettings] = useState(false);
  const [retention, setRetention] = useState(false);
  const [discarding, setDiscarding] = useState(false);
  const [tab, setTab] = useState('edit');
  const [panel, setPanel] = useState(null); // 'assistant' | 'outline' | null; the two share the side column
  const toggle = (which) => setPanel((p) => (p === which ? null : which));
  const [liveOff, setLiveOff] = useState(false); // the live check hit a 403 (no pipelines.create); stop auto-checking
  const validate = useAction();
  const drafting = useAction();
  const toast = useToast();
  const editor = useRef(null);
  const liveToken = useRef(0);
  // The schema and task catalogue drive the editor's completion, hover and the task assistant. Both
  // are static per build; a caller without tasks.view gets no task list and the assistant stays empty.
  const schema = usePoll(() => api('/api/pipeline-schema'), null);
  const taskList = usePoll(() => api('/api/tasks'), null);
  const tasks = taskList.data?.items ?? [];
  const original = file.data?.yaml ?? '';
  const text = edited ?? draft?.yaml ?? original;
  const dirty = text !== original;
  const unsaved = edited !== null && edited !== (draft?.yaml ?? original);

  // The draft comes with the file; the first read also goes to the branch the draft is for.
  const opened = useRef(false);
  useEffect(() => {
    if (!file.data) return;
    const d = (mayEdit && file.data.draft) || null;
    setDraft(d);
    if (d && !opened.current) setBranch(d.branch);
    opened.current = true;
  }, [file.data, mayEdit]);

  // Leaving with edits that are in no draft asks first.
  useEffect(() => {
    if (!unsaved) return undefined;
    const stop = (e) => e.preventDefault();
    window.addEventListener('beforeunload', stop);
    return () => window.removeEventListener('beforeunload', stop);
  }, [unsaved]);

  // saveDraft keeps the commit the edits started from, so the server can tell a later change of the
  // file by somebody else.
  const draftPath = `${base}/pipelines/${p.id}/draft`;
  const saveDraft = async () => {
    const next = { branch: file.data.branch, commit: draft?.commit ?? file.data.commit, yaml: text };
    const res = await drafting.run(() => api(draftPath, { method: 'PUT', body: next }));
    if (!res) return;
    setDraft({ ...next, savedAt: res.value.savedAt, changed: draft?.changed ?? false });
    toast('Draft saved. Only you see it.');
  };

  // applyCheck records a check result: its diagnostics, and its graph when the text compiled; a text
  // that did not compile keeps the last good graph but marks it stale.
  const applyCheck = (res) => {
    setCheck(res);
    // Kept when a later text does not parse and so names no templates; the same object when nothing is
    // new, so the editor offers them once.
    setTemplates((old) => {
      const next = { ...old, ...res.templates };
      return JSON.stringify(next) === JSON.stringify(old) ? old : next;
    });
    if (res.graph) {
      setGraph(res.graph);
      setGraphStale(false);
    } else if (graph) {
      setGraphStale(true);
    }
  };

  // Live validation: on a pause in typing, check the text as a run would (plan A2). One request in
  // flight, stale answers ignored; a 429 (rate limit) keeps the last result; a 403 (neither
  // pipelines.edit nor pipelines.create) stops auto-checking, leaving the manual Validate button.
  useEffect(() => {
    if (liveOff || !file.data || text === '') return undefined;
    const mine = ++liveToken.current;
    const timer = setTimeout(async () => {
      try {
        const res = await api(`${base}/pipeline-checks`, { method: 'POST', body: { yaml: text, connection: p.connection } });
        if (mine === liveToken.current) applyCheck(res);
      } catch (e) {
        if (e.status === 403) setLiveOff(true);
        // 429 and transient errors: keep the last result; the manual Validate reports a real failure.
      }
    }, 900);
    return () => clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, p.connection, file.data, liveOff]);

  const runCheck = async () => {
    const res = await validate.run(() => api(`${base}/pipeline-checks`, { method: 'POST', body: { yaml: text, connection: p.connection } }));
    if (res) applyCheck(res.value);
  };
  const change = (v) => {
    setEdited(v);
    if (liveOff) setCheck(null); // no live check to refresh it, so don't leave a stale verdict
  };
  const insertTask = (t) => {
    const req = (t.inputs ?? []).filter((i) => i.required);
    const lines = req.map((i) => `    ${i.name}: ${i.default ?? ''}`);
    const snippet = `- task: ${t.name}@${(t.versions?.[0] ?? '1').split('.')[0]}\n${lines.length ? `  inputs:\n${lines.join('\n')}\n` : ''}`;
    editor.current?.insert(snippet);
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
          {mayEdit && tasks.length > 0 && (
            <button type="button" aria-pressed={panel === 'assistant'} disabled={!file.data} onClick={() => toggle('assistant')}>
              Task assistant
            </button>
          )}
          <button type="button" aria-pressed={panel === 'outline'} disabled={!file.data} onClick={() => toggle('outline')}>
            Outline
          </button>
          {mayEdit && (
            <button type="button" disabled={!file.data} onClick={() => editor.current?.format()} title="Shift+Alt+F">
              Format
            </button>
          )}
          <button type="button" disabled={validate.busy || !file.data} onClick={runCheck}>
            {validate.busy && <Dots />}
            Validate
          </button>
          {mayEdit && (dirty || draft) && (
            <button type="button" onClick={() => setDiscarding(true)}>
              Discard edits
            </button>
          )}
          {mayEdit && (
            <button type="button" disabled={!unsaved || !file.data || drafting.busy} title="Keep your edits here without committing them" onClick={saveDraft}>
              {drafting.busy && <Dots />}
              Save draft
            </button>
          )}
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
      </div>
      {/* The result of Validate sits under the buttons, above the editor, where it is seen. */}
      <div className="mb-3 empty:hidden">
        <Diagnostics error={drafting.error && failure(drafting.error)} />
        {draft && <DraftNote draft={draft} where="committed" />}
        {draft?.changed && <p className="text-warn">{changedNote(p.yamlPath, file.data?.branch ?? branch)}</p>}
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
      <Tabs
        label="Editor views"
        tabs={[
          { id: 'edit', label: 'Edit' },
          { id: 'visualize', label: 'Visualize' },
        ]}
        value={tab}
        onChange={setTab}
      />
      <Panel poll={file}>
        {(f) => (
          <>
            {!f.exists && tab === 'edit' && (
              <p className="mb-2 text-sm text-ink-2">
                {p.yamlPath} is not on {f.branch} yet. {mayEdit ? 'Save creates it.' : ''}
              </p>
            )}
            {tab === 'visualize' ? (
              <Visualize graph={graph} stale={graphStale} />
            ) : (
              <div className="flex flex-wrap items-start gap-4">
                <div className="min-w-0 flex-[1_1_480px]">
                  <CodeEditor
                    ref={editor}
                    label={`YAML of ${p.yamlPath}`}
                    readOnly={!mayEdit}
                    value={text}
                    onChange={change}
                    diagnostics={check && !check.ok ? check.diagnostics.filter((d) => !String(d.file).includes('@')) : null}
                    onSave={() => mayEdit && dirty && setSaving(true)}
                    onFormatError={(m) => toast(m)}
                    schema={schema.data}
                    tasks={tasks}
                    templates={templates}
                  />
                </div>
                {panel === 'assistant' && mayEdit && <TaskAssistant tasks={tasks} onInsert={insertTask} onClose={() => setPanel(null)} />}
                {panel === 'outline' && <OutlinePanel text={text} onGoto={(line) => editor.current?.goto(line)} onClose={() => setPanel(null)} />}
              </div>
            )}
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
          warning={draft?.changed ? changedNote(p.yamlPath, file.data.branch) : ''}
          onClose={() => setSaving(false)}
          onDone={() => {
            setEdited(null);
            setDraft(null);
            file.reload();
          }}
        />
      )}
      {discarding && (
        <Discard
          path={draft && draftPath}
          onClose={() => setDiscarding(false)}
          onDone={() => {
            change(null);
            setDraft(null);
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

const changedNote = (path, branch) => `Somebody changed ${path} on ${branch} after you started this draft. Committing it replaces their change.`;

// DraftNote says that the editor shows a saved draft and since when. where is what has not happened
// to it yet. The template editor shows it too.
export function DraftNote({ draft, where }) {
  return (
    <p className="text-ink-2" role="status">
      Your draft, saved <Time iso={draft.savedAt} />. Not {where} yet, and only you see it.
    </p>
  );
}

// Discard drops the edits, and the saved draft at path when there is one.
function Discard({ path, onClose, onDone }) {
  const act = useAction();
  const submit = async () => {
    if (path && !(await act.run(() => api(path, { method: 'DELETE' })))) return;
    onDone();
    onClose();
  };
  return (
    <Dialog size="sm" title="Discard your edits?" onClose={onClose} onSubmit={submit} submitLabel="Discard edits" busy={act.busy} error={act.error} danger>
      <p>
        Your changes to this pipeline{path ? ', with the saved draft,' : ''} are removed and the file returns to the last committed version. This cannot be undone.
      </p>
    </Dialog>
  );
}

// stageDepth is a stage's dependency depth: 0 with no dependsOn, else one past its deepest
// dependency. It lays the DAG out in columns, left to right in execution order. A dependency the
// plan does not name (a filtered or missing stage) counts as depth 0, and a cycle is broken by the
// seen set, so the layout is always finite.
function stageColumns(stages) {
  const byName = {};
  stages.forEach((s) => (byName[s.name] = s));
  const memo = {};
  const depth = (name, seen) => {
    if (name in memo) return memo[name];
    const s = byName[name];
    if (!s || !s.dependsOn?.length || seen.has(name)) return 0;
    seen.add(name);
    const d = 1 + Math.max(...s.dependsOn.map((n) => depth(n, seen)));
    seen.delete(name);
    memo[name] = d;
    return d;
  };
  const cols = [];
  stages.forEach((s) => {
    const d = depth(s.name, new Set());
    (cols[d] ??= []).push(s);
  });
  return cols.filter(Boolean);
}

// Visualize draws the compiled stage and job DAG: one column per dependency depth (so execution
// runs left to right), each stage a card listing its jobs as nodes, with curved SVG arrows from each
// stage to the stages that depend on it. Hand-rolled with the app's tokens, no external graph library
// (the CSP refuses their injected styles and workers). The arrows are measured from the cards' laid-
// out positions; the "after: …" line under each card stays as the text fallback and for screen
// readers, since the arrows are visual only.
function Visualize({ graph, stale }) {
  const inner = useRef(null);
  const cards = useRef({}); // stage name -> card element
  const [edges, setEdges] = useState([]);
  // useId yields an id with colons, which are invalid in an SVG url(#id) reference; strip them.
  const markerId = `arrow-${useId().replace(/:/g, '')}`;
  const stages = graph?.stages ?? [];

  // Measure the arrows from the cards' positions after layout, and again whenever the box resizes
  // (a window resize, a font load, the panel opening). Positions are taken relative to the inner box,
  // so the horizontal scroll never shifts them.
  useLayoutEffect(() => {
    const el = inner.current;
    if (!el) return undefined;
    const measure = () => {
      const base = cssRect(el);
      const next = [];
      for (const s of stages) {
        for (const dep of s.dependsOn ?? []) {
          const a = cards.current[dep];
          const b = cards.current[s.name];
          if (!a || !b) continue; // a dependency on a stage not in the graph: no arrow
          const ra = cssRect(a);
          const rb = cssRect(b);
          next.push({
            key: `${dep}->${s.name}`,
            x1: ra.right - base.left,
            y1: ra.top + ra.height / 2 - base.top,
            x2: rb.left - base.left,
            y2: rb.top + rb.height / 2 - base.top,
          });
        }
      }
      setEdges(next);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [graph]);

  if (!graph || stages.length === 0) {
    return <p className="text-ink-2">Validate the pipeline, or fix the errors, to see its stages and jobs here.</p>;
  }
  const cols = stageColumns(stages);
  return (
    <div>
      {stale && <p className="mb-3 text-sm text-warn">The YAML does not compile right now, so this shows the last version that did.</p>}
      <div className="overflow-x-auto pb-2">
        <div ref={inner} className="relative w-max">
          <svg className="pointer-events-none absolute inset-0 h-full w-full overflow-visible text-ink-3" aria-hidden="true">
            <defs>
              <marker id={markerId} markerWidth="9" markerHeight="9" refX="7.5" refY="4.5" orient="auto">
                <path d="M0 0 L9 4.5 L0 9 z" fill="currentColor" />
              </marker>
            </defs>
            {edges.map((e) => (
              <path
                key={e.key}
                data-edge={e.key}
                d={`M ${e.x1} ${e.y1} C ${e.x1 + 40} ${e.y1}, ${e.x2 - 40} ${e.y2}, ${e.x2} ${e.y2}`}
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                markerEnd={`url(#${markerId})`}
              />
            ))}
          </svg>
          <div className="flex gap-10">
            {cols.map((col, i) => (
              <div key={i} className="flex min-w-[200px] flex-col gap-4">
                {col.map((s) => (
                  <div
                    key={s.name}
                    ref={(el) => {
                      if (el) cards.current[s.name] = el;
                      else delete cards.current[s.name];
                    }}
                    className="rounded-panel border border-rule bg-panel p-3 shadow-card"
                  >
                    <div className="font-semibold break-words">{s.displayName || s.name}</div>
                    <ul className="mt-2 flex flex-col gap-1">
                      {s.jobs.map((j) => (
                        <li key={j.name} className="rounded-ctl bg-tint px-2 py-1 text-sm break-words">
                          {j.displayName || j.name}
                          {j.kind === 'deployment' && <span className="ml-1.5 text-xs text-ink-2">deployment</span>}
                        </li>
                      ))}
                      {s.jobs.length === 0 && <li className="text-sm text-ink-2">No jobs</li>}
                    </ul>
                    {s.dependsOn?.length > 0 && <div className="mt-2 text-xs text-ink-2">after: {s.dependsOn.join(', ')}</div>}
                  </div>
                ))}
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}

// TaskAssistant lists the tasks by category; clicking one inserts a "- task:" snippet at the cursor,
// with its required inputs stubbed. It is searchable, and reads the same served task list that
// feeds the editor's completion.
function TaskAssistant({ tasks, onInsert, onClose }) {
  const [q, setQ] = useState('');
  const term = q.trim().toLowerCase();
  const shown = tasks.filter((t) => [t.name, t.friendlyName, t.category].some((v) => v && v.toLowerCase().includes(term)));
  const groups = {};
  shown.forEach((t) => (groups[t.category || 'Tasks'] ??= []).push(t));
  return (
    <aside className="flex w-[280px] max-w-full flex-col rounded-panel border border-rule bg-panel shadow-card">
      <div className="flex items-center justify-between border-b border-rule px-3 py-2">
        <h2 className="text-sm font-semibold">Task assistant</h2>
        <button type="button" className="icon" aria-label="Close the task assistant" onClick={onClose}>
          <Glyph name="close" />
        </button>
      </div>
      <div className="p-3">
        <input type="search" placeholder="Search tasks" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search tasks" className="w-full" />
      </div>
      <div className="max-h-[calc(60vh/var(--zoom))] overflow-auto px-3 pb-3">
        {Object.keys(groups)
          .sort()
          .map((cat) => (
            <section key={cat} className="mb-3">
              <h3 className="mb-1 text-xs font-semibold tracking-wide text-ink-2 uppercase">{cat}</h3>
              <ul className="flex flex-col gap-1">
                {groups[cat].map((t) => (
                  <li key={t.name}>
                    <button type="button" className="w-full text-left" onClick={() => onInsert(t)} title={t.description || `Insert ${t.name}`}>
                      {t.friendlyName || t.name}
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        {shown.length === 0 && <p className="text-sm text-ink-2">No task matches.</p>}
      </div>
    </aside>
  );
}

// OutlinePanel shows the stage/job/step tree of the current text (lib/outline.js); clicking a node
// jumps the editor to its line. It reads the editor's text, so it follows unsaved edits, and sits in
// the same side column as the task assistant (only one shows at a time).
function OutlinePanel({ text, onGoto, onClose }) {
  const tree = useMemo(() => outline(text), [text]);
  return (
    <aside className="flex w-[280px] max-w-full flex-col rounded-panel border border-rule bg-panel shadow-card">
      <div className="flex items-center justify-between border-b border-rule px-3 py-2">
        <h2 className="text-sm font-semibold">Outline</h2>
        <button type="button" className="icon" aria-label="Close the outline" onClick={onClose}>
          <Glyph name="close" />
        </button>
      </div>
      <div className="max-h-[calc(60vh/var(--zoom))] overflow-auto p-2">
        {tree.length === 0 ? (
          <p className="px-1 py-2 text-sm text-ink-2">No stages, jobs or steps yet. The outline fills in as you add them.</p>
        ) : (
          <OutlineNodes nodes={tree} onGoto={onGoto} depth={0} />
        )}
      </div>
    </aside>
  );
}

// OutlineNodes renders one level of the outline and recurses, indenting each level. The kind's
// initial (S, J or a step glyph) marks what a row is without taking the width a word would.
function OutlineNodes({ nodes, onGoto, depth }) {
  return (
    <ul>
      {nodes.map((n) => (
        <li key={`${n.line}:${n.kind}:${n.label}`}>
          <button
            type="button"
            className="flex w-full items-center gap-2 rounded-ctl py-1 pr-2 text-left text-sm hover:bg-tint"
            style={{ paddingLeft: `${depth * 14 + 8}px` }}
            title={`Go to line ${n.line}`}
            onClick={() => onGoto(n.line)}
          >
            <span className="w-4 shrink-0 text-center text-xs font-semibold text-ink-3 uppercase">{n.kind === 'step' ? '·' : n.kind[0]}</span>
            <span className="min-w-0 flex-1 truncate">{n.label}</span>
          </button>
          {n.children.length > 0 && <OutlineNodes nodes={n.children} onGoto={onGoto} depth={depth + 1} />}
        </li>
      ))}
    </ul>
  );
}

// Commit asks for the message and commits the text on top of the head the editor read. warning says
// what the commit would undo, when something.
function Commit({ base, path, repo, branch, commit, yaml, warning, onClose, onDone }) {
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
      {warning && <p className="mb-3.5 text-warn">{warning}</p>}
      <Field label="Commit message">
        <textarea required rows={3} maxLength={2000} value={message} onChange={(e) => setMessage(e.target.value)} />
      </Field>
    </Dialog>
  );
}
