// SPDX-License-Identifier: Apache-2.0
//
// Pipelines (plan R59-R63): Recent (pipelines with runs, newest run first), All (the folder tree)
// and Runs (the project's runs), with one search box that filters Recent and All by name. The
// list polls every 15 s (R74). RunHistory, StageStrip, FolderPicker and the New pipeline sheet are
// also the pipeline page's. Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { GIT_KINDS } from '../lib/admin.js';
import { allPages } from '../lib/dashboard.js';
import { folderPaths, folderTree, recent, runTitle } from '../lib/pipelines.js';
import { named, shortBranch } from '../lib/run.js';
import { projectPath } from '../lib/router.js';
import { statusOf } from '../lib/status.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { SideSheet } from '../ui/Dialog.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Select } from '../ui/Select.jsx';
import { Status } from '../ui/Status.jsx';
import { ROW, RULE } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';

const TABS = [
  { id: 'recent', label: 'Recent' },
  { id: 'all', label: 'All' },
  { id: 'runs', label: 'Runs' },
];

// The board: ruled rows under a 2px ink rule, a header row that phones hide, and the row's parts.
const HEAD = 'border-b border-rule px-1.5 py-2 text-xs font-semibold text-ink-2 max-sm:hidden';
const NAME = 'block truncate font-semibold no-underline hover:underline';
const LINK = 'block truncate no-underline hover:underline';
const SUB = 'block truncate text-[12.5px] text-ink-2';
const END = 'text-right text-sm whitespace-nowrap text-ink-2 tabular-nums';

// pipelinesOf reads every page of a project's pipelines.
// shortcut: Recent and All read every page of the pipeline list, add server-side recent order and folder paging when a project passes about 500 pipelines (TD-94)
export const pipelinesOf = (project) => allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`);

export default function Pipelines({ project, query, session }) {
  const [tab, setTab] = useState(TABS.some((t) => t.id === query.get('tab')) ? query.get('tab') : 'recent');
  const [search, setSearch] = useState('');
  const [adding, setAdding] = useState(false);
  const list = usePoll(() => pipelinesOf(project), 15000, [project]);
  const add = session.can('pipelines.create', project) && (
    <button type="button" className="primary" onClick={() => setAdding(true)}>
      New pipeline
    </button>
  );
  const q = search.trim().toLowerCase();
  const found = (list.data ?? []).filter((p) => p.name.toLowerCase().includes(q));
  const shown = tab === 'recent' ? recent(found) : found;
  const noun = (n) => `${n} ${n === 1 ? 'pipeline' : 'pipelines'}`;
  return (
    <>
      <PageHeader title="Pipelines" description={`Pipelines of ${project}`} actions={add} />
      <Tabs label="Pipeline views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'runs' ? (
        <ProjectRuns project={project} pipelines={list.data ?? []} />
      ) : (
        <>
          <Toolbar searchLabel="Search pipelines" search={search} onSearch={setSearch} count={list.data && noun(shown.length)} />
          <Panel poll={list} empty={(d) => d.length === 0} emptyText={`No pipeline in ${project} yet. Create one to start running builds.`} emptyAction={add}>
            {() =>
              shown.length === 0 ? (
                <div className={RULE}>
                  <Empty>{q ? `No pipeline name contains “${search.trim()}”.` : 'No pipeline has run yet. Open one from All and run it.'}</Empty>
                </div>
              ) : tab === 'recent' ? (
                <Recent project={project} pipelines={shown} />
              ) : (
                <Tree project={project} node={folderTree(shown)} open={q !== ''} />
              )
            }
          </Panel>
        </>
      )}
      {adding && <NewPipeline project={project} pipelines={list.data ?? []} onClose={() => setAdding(false)} />}
    </>
  );
}

const pipeHref = (project, p) => projectPath(project, `/pipelines/${p.id}`);

// Recent: each pipeline with its last run, its reason, requester and branch, then when and how long (R60).
// A phone keeps the lamp, the name and the time on line 1 and the run title on line 2 (AE7).
const RECENT = 'grid grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-x-3.5 gap-y-0.5 sm:grid-cols-[16px_minmax(0,1fr)_minmax(0,1.3fr)_96px_80px]';

function Recent({ project, pipelines }) {
  return (
    <div role="region" aria-label="Recent pipelines" className={RULE}>
      <div aria-hidden="true" className={`${RECENT} ${HEAD}`}>
        <span />
        <span>Pipeline</span>
        <span>Last run</span>
        <span className="text-right">Started</span>
        <span className="text-right">Duration</span>
      </div>
      <ul>
        {pipelines.map((p) => {
          const r = p.lastRun;
          return (
            <li key={p.id} className={`${RECENT} ${ROW}`}>
              <Status status={r.status} result={r.result} reason={r.waitingReason} compact />
              <span className="min-w-0">
                <a className={NAME} href={pipeHref(project, p)}>
                  {p.name}
                </a>
                {p.folder && <span className={`${SUB} max-sm:hidden`}>{p.folder}</span>}
              </span>
              <span className="min-w-0 max-sm:col-span-2 max-sm:col-start-2 max-sm:row-start-2">
                <a className={LINK} href={`/runs/${r.id}`}>
                  {runTitle(r)}
                </a>
                <span className={`${SUB} max-sm:hidden`}>
                  {r.reason}
                  {r.requestedBy && ` by ${r.requestedBy}`}, {shortBranch(r.sourceBranch)}
                </span>
              </span>
              <span className={`${END} max-sm:col-start-3 max-sm:row-start-1`}>
                <Time iso={r.startedAt ?? r.createdAt} />
              </span>
              <span className={`${END} max-sm:hidden`}>
                <Duration start={r.startedAt} end={r.finishedAt} />
              </span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

// Tree: the All tab's folders, each a disclosure button, then its pipelines (R61). open shows
// every folder, as while searching.
const PIPE = 'grid grid-cols-[16px_minmax(0,1fr)] items-center gap-x-3.5 gap-y-0.5 sm:grid-cols-[16px_minmax(0,1fr)_minmax(0,1.3fr)]';

function Tree({ project, node, open }) {
  const [closed, setClosed] = useState(() => new Set());
  const toggle = (path) => setClosed((c) => new Set(c.has(path) ? [...c].filter((x) => x !== path) : [...c, path]));
  const level = (n, top) => (
    <ul className={top ? RULE : 'pl-[22px]'}>
      {n.folders.map((f) => {
        const expanded = open || !closed.has(f.path);
        return (
          <li key={f.path}>
            <button
              type="button"
              className="min-h-10 w-full justify-start rounded-none border-x-0 border-t-0 border-rule px-1.5 max-sm:min-h-11"
              aria-expanded={expanded}
              onClick={() => toggle(f.path)}
            >
              <Glyph name={expanded ? 'chevron' : 'next'} />
              <Glyph name="folder" />
              {f.name}
            </button>
            {expanded && level(f)}
          </li>
        );
      })}
      {n.pipelines.map((p) => (
        <li key={p.id} className={`${PIPE} ${ROW}`}>
          {p.lastRun ? <Status status={p.lastRun.status} result={p.lastRun.result} reason={p.lastRun.waitingReason} compact /> : <Icon name="unknown" />}
          <a className={NAME} href={pipeHref(project, p)}>
            {p.name}
          </a>
          {p.lastRun ? (
            <a className={`${LINK} max-sm:col-start-2`} href={`/runs/${p.lastRun.id}`}>
              {runTitle(p.lastRun)}
            </a>
          ) : (
            <span className="text-ink-2 max-sm:col-start-2">No runs yet</span>
          )}
        </li>
      ))}
    </ul>
  );
  return level(node, true);
}

const ALL = 'all';

// ProjectRuns: the Runs tab, every run of the project or of one picked pipeline (R62).
function ProjectRuns({ project, pipelines }) {
  const [pipelineId, setPipelineId] = useState(ALL);
  const picked = pipelines.find((p) => String(p.id) === pipelineId);
  const options = [{ value: ALL, label: 'All pipelines' }, ...pipelines.map((p) => ({ value: String(p.id), label: p.name }))];
  return (
    <RunHistory
      project={project}
      pipelineId={picked?.id}
      names={new Map(pipelines.map((p) => [p.id, p.name]))}
      filters={<Select label="Pipeline" hideLabel value={pipelineId} onChange={setPipelineId} options={options} />}
      emptyText={picked ? `No run of ${picked.name} yet. Open the pipeline to run it.` : `No run in ${project} yet. Open a pipeline to run it.`}
    />
  );
}

// StageStrip: a run's stages as lamps in stage order (R67), each named for screen readers and on hover.
export function StageStrip({ run }) {
  return (
    <ol className="flex flex-wrap gap-1" aria-label={`Stages of ${run.buildNumber}`}>
      {run.stages.map((s) => {
        const { label, lamp } = statusOf(s);
        const text = `${named(s.name)}: ${label}`;
        return (
          <li key={s.name} title={text} className="flex">
            <Icon name={lamp} />
            <span className="sr-only">{text}</span>
          </li>
        );
      })}
    </ol>
  );
}

// RunHistory is the project's runs, or one pipeline's, newest first with Load more (R62, R67);
// names (pipeline id to name) adds the Pipeline column, filters go in the toolbar. A phone keeps
// the lamp, the run and its times.
const HISTORY = 'grid grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-x-3.5 gap-y-0.5';
const WITH_NAMES = 'sm:grid-cols-[16px_minmax(0,1fr)_minmax(0,160px)_minmax(0,auto)_96px]';
const WITHOUT_NAMES = 'sm:grid-cols-[16px_minmax(0,1fr)_minmax(0,auto)_96px]';

export function RunHistory({ project, pipelineId, names, filters, emptyText }) {
  const base = `/api/runs?project=${encodeURIComponent(project)}${pipelineId ? `&pipelineId=${pipelineId}` : ''}&limit=50`;
  const poll = usePoll(() => api(base), 15000, [base]);
  const [older, setOlder] = useState({ base, items: [], cursor: undefined });
  const more = useAction();
  const mine = older.base === base ? older : { items: [], cursor: undefined };
  const next = mine.cursor === undefined ? poll.data?.nextCursor : mine.cursor;
  const loadMore = () =>
    more.run(async () => {
      const page = await api(`${base}&cursor=${encodeURIComponent(next)}`);
      setOlder({ base, items: [...mine.items, ...page.items], cursor: page.nextCursor });
    });
  const runs = (d) => {
    const seen = new Set();
    return [...d.items, ...mine.items].filter((r) => !seen.has(r.id) && seen.add(r.id));
  };
  const cols = `${HISTORY} ${names ? WITH_NAMES : WITHOUT_NAMES}`;
  return (
    <>
      {filters && <div className="sm:max-w-[360px]">{filters}</div>}
      <Panel poll={poll} empty={(d) => d.items.length === 0} emptyText={emptyText}>
        {(d) => (
          <>
            <div role="region" aria-label="Runs" className={RULE}>
              <div aria-hidden="true" className={`${cols} ${HEAD}`}>
                <span />
                <span>Run</span>
                {names && <span>Pipeline</span>}
                <span>Stages</span>
                <span className="text-right">Started</span>
              </div>
              <ul>
                {runs(d).map((r) => (
                  <li key={r.id} className={`${cols} ${ROW}`}>
                    <Status status={r.status} result={r.result} reason={r.waitingReason} compact />
                    <span className="min-w-0">
                      <a className={NAME} href={`/runs/${r.id}`}>
                        {runTitle(r)}
                      </a>
                      <span className={SUB}>
                        {r.reason}
                        {r.requestedBy && ` by ${r.requestedBy}`}, {shortBranch(r.sourceBranch)} <span className="font-mono">{r.sourceSha.slice(0, 7)}</span>
                      </span>
                    </span>
                    {names && <span className="truncate max-sm:hidden">{names.get(r.pipelineId) ?? <span className="text-ink-2">-</span>}</span>}
                    <span className="min-w-0 max-sm:hidden">
                      <StageStrip run={r} />
                    </span>
                    <span className={`${END} flex flex-col items-end`}>
                      <Time iso={r.startedAt ?? r.createdAt} />
                      <Duration start={r.startedAt} end={r.finishedAt} />
                    </span>
                  </li>
                ))}
              </ul>
            </div>
            {next && (
              <div className="mt-3.5">
                <button type="button" onClick={loadMore} disabled={more.busy}>
                  Load more
                </button>
              </div>
            )}
            <Diagnostics error={more.error} />
          </>
        )}
      </Panel>
    </>
  );
}

const ROOT = '/';

// FolderPicker picks a folder the project's pipelines already use, or takes a new path, which wins
// (R63). It calls onChange with the folder path, "" for the root.
export function FolderPicker({ value, onChange, pipelines }) {
  const known = folderPaths(pipelines);
  const [picked, setPicked] = useState(known.includes(value) ? value : ROOT);
  const [typed, setTyped] = useState('');
  const set = (p, t) => {
    setPicked(p);
    setTyped(t);
    onChange(t.trim() || (p === ROOT ? '' : p));
  };
  return (
    <>
      <Select label="Folder" value={picked} onChange={(v) => set(v, typed)} options={[{ value: ROOT, label: 'No folder' }, ...known.map((f) => ({ value: f, label: f }))]} />
      <Field label="New folder" hint="Optional. Names separated by /, such as web/frontend. It wins over the folder above.">
        <input value={typed} onChange={(e) => set(picked, e.target.value)} />
      </Field>
    </>
  );
}

function NewPipeline({ project, pipelines, onClose }) {
  const conns = usePoll(async () => (await allPages(api, '/api/connections')).filter((c) => c.project === project && GIT_KINDS.includes(c.kind)), null, [project]);
  const [f, setF] = useState({ name: '', connection: '', repo: '', defaultBranch: 'main', yamlPath: 'pipeline.yml', folder: '' });
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.value });
  const connection = f.connection || conns.data?.[0]?.name || '';
  const submit = async () => {
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines`, { method: 'POST', body: { ...f, connection } }));
    if (res) navigate(projectPath(project, `/pipelines/${res.value.id}`));
  };
  return (
    <SideSheet title="New pipeline" onClose={onClose} onSubmit={submit} submitLabel="Create pipeline" busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={f.name} onChange={set('name')} />
      </Field>
      <div className="mb-3.5">
        <Select
          label="Connection"
          value={connection}
          onChange={(v) => setF({ ...f, connection: v })}
          options={(conns.data ?? []).map((c) => ({ value: c.name, label: c.name }))}
        />
        <p className="-mt-[9px] text-sm text-ink-2">A git connection of this project.</p>
      </div>
      {conns.data?.length === 0 && <p className="rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn">This project has no git connection. Create one under Connections first.</p>}
      <Diagnostics error={conns.error} />
      <Field label="Repository" hint="The repository path under the connection, for example platform/orders-api.">
        <input required value={f.repo} onChange={set('repo')} />
      </Field>
      <Field label="Default branch">
        <input required value={f.defaultBranch} onChange={set('defaultBranch')} />
      </Field>
      <Field label="YAML path">
        <input required value={f.yamlPath} onChange={set('yamlPath')} />
      </Field>
      <FolderPicker value="" onChange={(folder) => setF((x) => ({ ...x, folder }))} pipelines={pipelines} />
    </SideSheet>
  );
}
