// SPDX-License-Identifier: Apache-2.0
//
// Pipelines (plan R59-R63, M14e design 3): Recent (the starred pipelines, then pipelines with runs,
// newest run first), All (the folder tree, a star and a menu per pipeline) and Runs (the project's
// runs behind a filter bar), with one search box that filters Recent and All by name. The list
// polls every 15 s (R74). The tree is the union of the folder records and the pipelines' folders
// (ADR 0025), so a folder made with New folder shows before it holds a pipeline. RunHistory,
// RunFilters, TriggerLine, useStars, Move, DeletePipeline and copyLink are also the
// pipeline page's; EditPipeline is the YAML editor's Settings.
// New pipeline is the wizard page (screens/NewPipeline.jsx). Props: see the route table in app.jsx.
import { useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { NAME_HINT } from '../lib/names.js';
import { allPages } from '../lib/dashboard.js';
import { activeFilters, deletionItems, filterQuery, filtersFromSearch, searchWithFilters, pipelineDeletionBlocker, folderTree, keepPending, myPin, requesterOf, runTitle, shortSha, starFirst, triggerGlyph, triggerLabel } from '../lib/pipelines.js';
import { bytes, shortBranch } from '../lib/run.js';
import { projectPath } from '../lib/router.js';
import { navigate, useAction, usePoll, useSession } from '../hooks.js';
import { Avatar } from '../ui/Avatar.jsx';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { CheckingDelete, DangerDelete } from '../ui/DangerDelete.jsx';
import { BranchSelect } from '../ui/BranchSelect.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Empty } from '../ui/Empty.jsx';
import { Field } from '../ui/Field.jsx';
import { FolderPicker } from '../ui/FolderPicker.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { PipeGlyph } from '../ui/PipeGlyph.jsx';
import { Select } from '../ui/Select.jsx';
import { StageStrip } from '../ui/StageStrip.jsx';
import { Status } from '../ui/Status.jsx';
import { ROW } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useToast } from '../ui/Toast.jsx';
import { DeleteRun } from './run/DeleteRun.jsx';
import { LeasesDialog } from './run/Retention.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { settings } from '../lib/prefs.js';

const TABS = [
  { id: 'recent', label: 'Recent' },
  { id: 'all', label: 'All' },
  { id: 'runs', label: 'Runs' },
];

// The board's header row (phones hide it) and the row's parts.
const HEAD = 'border-b border-rule px-1.5 py-2 text-xs font-semibold text-ink-2 max-sm:hidden';
const NAME = 'block truncate font-semibold no-underline hover:underline';
const LINK = 'block truncate no-underline hover:underline';
const SUB = 'flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[12.5px] text-ink-2';
const END = 'text-sm whitespace-nowrap text-ink-2 tabular-nums';

// PAUSED is the tooltip of a run action that a disabled pipeline refuses.
export const PAUSED = 'The pipeline is disabled. Resume it to run it.';

// pipelinesOf reads every page of a project's pipelines.
// shortcut: Recent and All read every page of the pipeline list, add server-side recent order and folder paging when a project passes about 500 pipelines (TD-94)
export const pipelinesOf = (project) => allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`);

// foldersOf reads the project's folder records ({path, ...}); the route answers a page like the other lists.
const foldersOf = (project) => allPages(api, `/api/projects/${encodeURIComponent(project)}/folders`);

// copyLink copies the absolute address of path and says so; a browser without clipboard access says that instead.
export async function copyLink(path, toast) {
  try {
    await navigator.clipboard.writeText(`${location.origin}${path}`);
    toast('Link copied');
  } catch {
    toast('Could not copy the link. Copy it from the address bar.');
  }
}

// useStars gives a list's star state: isFav(p) is the star as the caller sees it now, toggle(p)
// flips it at once and puts it back, with a toast, when the server refuses (200 stars at most). A
// poll that brings fresh data drops the flips the server has answered, since it carries its answer;
// a flip whose call is still in flight stays, so a poll cannot undo it before the server has it.
export function useStars(project, data) {
  const [flips, setFlips] = useState({});
  const inFlight = useRef(new Map()); // pipeline id -> calls not answered yet
  const toast = useToast();
  useEffect(() => setFlips((f) => keepPending(f, inFlight.current)), [data]);
  const isFav = (p) => flips[p.id] ?? p.favourite;
  const toggle = async (p) => {
    const next = !isFav(p);
    setFlips((f) => ({ ...f, [p.id]: next }));
    inFlight.current.set(p.id, (inFlight.current.get(p.id) ?? 0) + 1);
    try {
      await api(`/api/projects/${encodeURIComponent(project)}/pipelines/${p.id}/favourite`, { method: next ? 'PUT' : 'DELETE' });
    } catch (e) {
      setFlips((f) => ({ ...f, [p.id]: !next }));
      toast(e.code === 'too_many_favourites' ? 'You can star up to 200 pipelines. Unstar one first.' : e.message);
    } finally {
      inFlight.current.set(p.id, inFlight.current.get(p.id) - 1);
    }
  };
  return { isFav, toggle };
}

// useDebounced is value once it has stopped changing for ms.
function useDebounced(value, ms) {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export default function Pipelines({ project, query, session }) {
  const [tab, setTab] = useState(TABS.some((t) => t.id === query.get('tab')) ? query.get('tab') : 'recent');
  const [search, setSearch] = useState('');
  const [starredOnly, setStarredOnly] = useState(false);
  const [newFolderAt, setNewFolderAt] = useState(null); // null closed, '' root, 'parent/' a subfolder
  const [renamingFolder, setRenamingFolder] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [running, setRunning] = useState(null);
  const [moving, setMoving] = useState(null);
  const [removing, setRemoving] = useState(null);
  const toast = useToast();
  const list = usePoll(async () => {
    const [pipelines, folders] = await Promise.all([pipelinesOf(project), foldersOf(project)]);
    return { pipelines, folders };
  }, 15000, [project]);
  const stars = useStars(project, list.data);
  const add = session.can('pipelines.create', project) && (
    <button type="button" className="primary" onClick={() => navigate(projectPath(project, '/pipelines/new'))}>
      New pipeline
    </button>
  );
  const canCreateFolder = session.can('pipelines.folders.create', project);
  const addFolder = canCreateFolder && (
    <button type="button" onClick={() => setNewFolderAt('')}>
      New folder
    </button>
  );
  const canDelete = session.can('pipelines.folders.delete', project);
  // Rename moves the folders of pipelines the caller may not own, so it needs pipelines.move at All,
  // the same bar the server sets (DeletePipeline's force delete needs runs.delete at All likewise).
  const canRenameFolder = session.scope('pipelines.move', project) === 'all';
  const q = search.trim().toLowerCase();
  const found = (list.data?.pipelines ?? []).filter((p) => p.name.toLowerCase().includes(q) && (!starredOnly || stars.isFav(p)));
  const filtering = q !== '' || starredOnly;
  const shown = tab === 'recent' ? found.filter((p) => p.lastRun || stars.isFav(p)) : found;
  const noun = (n) => `${n} ${n === 1 ? 'pipeline' : 'pipelines'}`;
  const menu = (p) => [
    session.can('runs.queue', project) && p.enabled && { label: 'Run pipeline', onSelect: () => setRunning(p) },
    session.can('pipelines.edit', project) && { label: 'Edit', href: projectPath(project, `/pipelines/${p.id}/edit`) },
    session.can('pipelines.move', project) && { label: 'Move to folder', onSelect: () => setMoving(p) },
    { label: 'Copy link', onSelect: () => copyLink(pipeHref(project, p), toast) },
    session.can('pipelines.delete', project) && { label: 'Delete', danger: true, onSelect: () => setRemoving(p) },
  ].filter(Boolean);
  // A folder's menu (R61 enriched): Rename and a New folder under it, New pipeline into it, and Delete
  // for an empty record-backed folder. Each item is gated on its own, so a caller may see some and not
  // others; a folder with none shows no menu.
  const folderMenu = (f) => [
    canRenameFolder && { label: 'Rename', onSelect: () => setRenamingFolder(f.path) },
    session.can('pipelines.create', project) && { label: 'New pipeline', href: projectPath(project, '/pipelines/new') + '?folder=' + encodeURIComponent(f.path) },
    canCreateFolder && { label: 'New folder', onSelect: () => setNewFolderAt(f.path + '/') },
    f.record && canDelete && { label: 'Delete folder', danger: true, onSelect: () => setDeleting(f.path) },
  ].filter(Boolean);
  return (
    <>
      <PageHeader title="Pipelines" description={`Pipelines of ${project}`} actions={add} />
      <Tabs label="Pipeline views" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'runs' ? (
        <ProjectRuns project={project} pipelines={list.data?.pipelines ?? []} session={session} />
      ) : (
        <>
          <Toolbar searchLabel="Search pipelines" search={search} onSearch={setSearch} count={list.data && noun(shown.length)}>
            <button type="button" aria-pressed={starredOnly} className="aria-pressed:bg-brand aria-pressed:text-on-ink" onClick={() => setStarredOnly(!starredOnly)}>
              <PipeGlyph name="star" filled={starredOnly} />
              Starred only
            </button>
          </Toolbar>
          <Panel
            title={tab === 'recent' ? 'Recently run pipelines' : 'All pipelines'}
            actions={tab === 'all' && addFolder}
            poll={list}
            empty={(d) => d.pipelines.length === 0 && d.folders.length === 0}
            emptyText={`No pipeline in ${project} yet. Create one to start running builds.`}
          >
            {(d) =>
              shown.length === 0 && !(tab === 'all' && !filtering && d.folders.length > 0) ? (
                <Empty>
                  {q ? `No pipeline name contains “${search.trim()}”.` : starredOnly ? 'No starred pipeline here. Star one from All.' : 'No pipeline has run yet. Open one from All and run it.'}
                </Empty>
              ) : tab === 'recent' ? (
                <Recent project={project} pipelines={shown} stars={stars} />
              ) : (
                <Tree project={project} node={folderTree(shown, filtering ? [] : d.folders)} open={filtering} stars={stars} menu={menu} folderMenu={folderMenu} />
              )
            }
          </Panel>
        </>
      )}
      {running && <QueueDialog project={project} pipeline={running} onClose={() => setRunning(null)} />}
      {moving && <Move project={project} pipeline={moving} pipelines={list.data?.pipelines ?? []} onClose={() => setMoving(null)} onMoved={list.reload} />}
      {removing && (
        <DeletePipeline
          project={project}
          pipeline={removing}
          onClose={(done) => {
            setRemoving(null);
            if (done) list.reload();
          }}
        />
      )}
      {newFolderAt !== null && (
        <NewFolder
          project={project}
          initial={newFolderAt}
          onClose={() => setNewFolderAt(null)}
          onCreated={(path) => {
            setNewFolderAt(null);
            toast(`Folder ${path} created`);
            list.reload();
          }}
        />
      )}
      {renamingFolder !== null && (
        <RenameFolder
          project={project}
          path={renamingFolder}
          onClose={() => setRenamingFolder(null)}
          onRenamed={(path) => {
            setRenamingFolder(null);
            toast(`Folder renamed to ${path}`);
            list.reload();
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete folder ${deleting}?`}
          label="Delete folder"
          path={`/api/projects/${encodeURIComponent(project)}/folders?path=${encodeURIComponent(deleting)}`}
          text={`The folder ${deleting} goes. A folder that holds a pipeline or another folder cannot be deleted; move the pipelines out first.`}
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast(`Folder ${deleting} deleted`);
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

const pipeHref = (project, p) => projectPath(project, `/pipelines/${p.id}`);

// TriggerLine is a run's trigger as the lists show it: the trigger glyph and label, the requester's
// avatar (and name unless the caller only wants the avatar), then the branch. children go last,
// for the commit and the pin of a run row.
function TriggerLine({ run, avatarOnly = false, children }) {
  const who = requesterOf(run);
  return (
    <span className={SUB}>
      <PipeGlyph name={triggerGlyph(run.reason)} size={14} />
      <span className="shrink-0">{triggerLabel(run.reason)}</span>
      {who && (
        <>
          <Avatar name={who} />
          <span className={avatarOnly ? 'sr-only' : 'truncate'}>{who}</span>
        </>
      )}
      <span className="ml-1 flex min-w-0 items-center gap-1">
        <Glyph name="branch" size={14} />
        <span className="truncate font-mono">{shortBranch(run.sourceBranch)}</span>
      </span>
      {children}
    </span>
  );
}

// When and how long, one above the other, with their glyphs; short drops the duration on a phone and
// wrap puts them side by side there.
function WhenLine({ run, short = false, wrap = false }) {
  return (
    <span className={`${END} flex flex-col items-start gap-0.5 ${wrap ? 'max-sm:flex-row max-sm:gap-3.5' : ''}`}>
      <span className="flex items-center gap-1.5">
        <PipeGlyph name="date" size={14} />
        <Time iso={run.startedAt ?? run.createdAt} />
      </span>
      <span className={`flex items-center gap-1.5 ${short ? 'max-sm:hidden' : ''}`}>
        <PipeGlyph name="timer" size={14} />
        <Duration start={run.startedAt} end={run.finishedAt} />
      </span>
    </span>
  );
}

// Recent: the starred pipelines first, then each pipeline with its last run, its trigger and when
// and how long (R60). A phone keeps the lamp, the name and the time on line 1 and the run title on
// line 2 (AE7).
const RECENT = 'grid grid-cols-[16px_minmax(0,1fr)_auto] items-center gap-x-3.5 gap-y-0.5 sm:grid-cols-[16px_minmax(0,1fr)_minmax(0,1.5fr)_120px]';

function Recent({ project, pipelines, stars }) {
  const { starred, others } = starFirst(pipelines, stars.isFav);
  const block = (title, rows) =>
    rows.length > 0 && (
      <>
        {title && <h3 className="px-1.5 pt-3 pb-1 text-[14.5px] font-bold">{title}</h3>}
        <ul>
          {rows.map((p) => (
            <RecentRow key={p.id} project={project} p={p} />
          ))}
        </ul>
      </>
    );
  return (
    <div role="region" aria-label="Recent pipelines">
      <div aria-hidden="true" className={`${RECENT} ${HEAD}`}>
        <span />
        <span>Pipeline</span>
        <span>Last run</span>
        <span />
      </div>
      {block(starred.length > 0 && 'Starred', starred)}
      {block(starred.length > 0 && others.length > 0 && 'Recent', others)}
    </div>
  );
}

function RecentRow({ project, p }) {
  const r = p.lastRun;
  return (
    <li className={`${RECENT} ${ROW}`}>
      {r ? <Status status={r.status} result={r.result} reason={r.waitingReason} compact /> : <Icon name="unknown" />}
      <span className="min-w-0">
        <a className={NAME} href={pipeHref(project, p)}>
          {p.name}
        </a>
        {!p.enabled && <Chip lamp="disabled">Disabled</Chip>}
        {p.folder && (
          <span className={`${SUB} max-sm:hidden`}>
            <Glyph name="folder" size={14} />
            <span className="truncate">{p.folder}</span>
          </span>
        )}
      </span>
      {r ? (
        <>
          <span className="min-w-0 max-sm:col-span-2 max-sm:col-start-2 max-sm:row-start-2">
            <a className={LINK} href={`/runs/${r.id}`}>
              {runTitle(r)}
            </a>
            <span className="max-sm:hidden">
              <TriggerLine run={r} avatarOnly />
            </span>
          </span>
          <span className="max-sm:col-start-3 max-sm:row-start-1 max-sm:justify-self-end">
            <WhenLine run={r} short />
          </span>
        </>
      ) : (
        <span className="min-w-0 text-ink-2 max-sm:col-span-2 max-sm:col-start-2 max-sm:row-start-2">No runs yet</span>
      )}
    </li>
  );
}

// Tree: the All tab's folders, each a disclosure button, then its pipelines with a star and a menu
// (R61). open shows every folder, as while searching. folderMenu(f) is the folder's menu items and
// menu(p) the pipeline's; a folder whose menu comes back empty shows none. Delete folder is in the
// folder menu only for a record-backed folder (ADR 0025).
function Tree({ project, node, open, stars, menu, folderMenu }) {
  const [closed, setClosed] = useState(() => new Set());
  const toggle = (path) => setClosed((c) => new Set(c.has(path) ? [...c].filter((x) => x !== path) : [...c, path]));
  const level = (n, top) => (
    <ul className={top ? undefined : 'pl-[22px]'}>
      {n.folders.map((f) => {
        const expanded = open || !closed.has(f.path);
        return (
          <li key={f.path}>
            <div className="flex items-center border-b border-rule">
              <button
                type="button"
                className="min-h-10 min-w-0 flex-1 justify-start rounded-none border-0 px-1.5 max-sm:min-h-11"
                aria-expanded={expanded}
                onClick={() => toggle(f.path)}
              >
                <Glyph name={expanded ? 'chevron' : 'next'} />
                <Glyph name="folder" />
                {f.name}
              </button>
              {folderMenu(f).length > 0 && <OverflowMenu label={`More actions for folder ${f.path}`} items={folderMenu(f)} />}
            </div>
            {expanded && level(f)}
          </li>
        );
      })}
      {n.pipelines.map((p) => {
        const on = stars.isFav(p);
        return (
          <li key={p.id} className={`flex items-center gap-x-3.5 ${ROW}`}>
            {p.lastRun ? <Status status={p.lastRun.status} result={p.lastRun.result} reason={p.lastRun.waitingReason} compact /> : <Icon name="unknown" />}
            <span className="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-baseline sm:gap-x-3">
              <a className={`${NAME} sm:max-w-[60%] sm:shrink-0`} href={pipeHref(project, p)}>
                {p.name}
              </a>
              {!p.enabled && (
                <span className="shrink-0">
                  <Chip lamp="disabled">Disabled</Chip>
                </span>
              )}
              {p.lastRun ? (
                <a className={`${LINK} min-w-0 text-ink-2`} href={`/runs/${p.lastRun.id}`}>
                  {runTitle(p.lastRun)}
                </a>
              ) : (
                <span className="text-ink-2">No runs yet</span>
              )}
            </span>
            <button type="button" className={`icon ${on ? 'text-warn' : ''}`} aria-label={`Star ${p.name}`} aria-pressed={on} onClick={() => stars.toggle(p)}>
              <PipeGlyph name="star" filled={on} />
            </button>
            <OverflowMenu label={`More actions for pipeline ${p.name}`} items={menu(p)} />
          </li>
        );
      })}
    </ul>
  );
  return level(node, true);
}

// ProjectRuns: the Runs tab, every run of the project behind the filter bar (R62).
function ProjectRuns({ project, pipelines, session }) {
  return (
    <RunHistory
      project={project}
      session={session}
      title="All pipeline runs"
      names={new Map(pipelines.map((p) => [p.id, p.name]))}
      fields={['state', 'repository', 'requestedFor', 'branch']}
      emptyText={`No run in ${project} yet. Open a pipeline to run it.`}
    />
  );
}

const ANY = { state: 'Any state', repository: 'Any repository', requestedFor: 'Anyone', branch: 'Any branch' };
const LABEL = { state: 'State', repository: 'Repository', requestedFor: 'Requested for', branch: 'Branch' };
const STATES = ['queued', 'running', 'waiting', 'succeeded', 'failed', 'canceled'];

// RunFilters is the fields of the runs filter bar: a text filter for a pipeline name or run number
// and a picker for each of fields (state, repository, requestedFor, branch), fed by the project's
// facets, then a button that clears them all. filters is {q, state, repository, requestedFor,
// branch}; onChange gets the whole object.
function RunFilters({ project, filters, onChange, fields, className = '' }) {
  const facets = usePoll(() => api(`/api/runs/facets?project=${encodeURIComponent(project)}`), null, [project]);
  const values = {
    state: STATES.map((s) => s[0].toUpperCase() + s.slice(1)).map((label, i) => ({ value: STATES[i], label })),
    repository: (facets.data?.repositories ?? []).map((v) => ({ value: v, label: v })),
    requestedFor: (facets.data?.requesters ?? []).map((v) => ({ value: v, label: v })),
    branch: (facets.data?.branches ?? []).map((v) => ({ value: v, label: v })),
  };
  const set = (k) => (v) => onChange({ ...filters, [k]: v });
  return (
    <div className={`flex flex-wrap items-center gap-x-3 ${className}`}>
      <label className="relative mb-3.5 flex min-w-0 flex-[1_1_220px] items-center text-ink-2">
        <span className="pointer-events-none absolute left-2.5 grid place-items-center">
          <PipeGlyph name="filter" />
        </span>
        <span className="sr-only">Filter by pipeline name or run number</span>
        <input type="search" className="pl-8" placeholder="Filter by pipeline name or run number" value={filters.q ?? ''} onChange={(e) => set('q')(e.target.value)} />
      </label>
      {fields.map((k) => (
        <div key={k} className="min-w-0 flex-[0_1_170px] max-sm:flex-[1_1_100%]">
          <Select label={LABEL[k]} hideLabel value={filters[k] ?? ''} onChange={set(k)} options={[{ value: '', label: ANY[k] }, ...values[k]]} />
        </div>
      ))}
      <button
        type="button"
        className="icon mb-3.5 text-ink hover:bg-tint disabled:text-ink-2 disabled:opacity-40"
        aria-label="Clear filters"
        title="Clear filters"
        onClick={() => onChange({})}
        disabled={activeFilters(filters) === 0}
      >
        <Glyph name="close" />
      </button>
    </div>
  );
}

// RunHistory is the project's runs, or one pipeline's, newest first behind the filters, with Load
// more (R62, R67). names (pipeline id to name) adds the Pipeline column; fields are the pickers of
// the filter bar; toggle keeps the bar behind a filter button until it is asked for or a filter is
// set (the pipeline page); title heads the card. A phone shows the bar in a dialog behind a Filters
// button. Each row has a menu: Cancel (an unfinished run, runs.cancel), Retain, Release my pin, View
// retention leases, Delete (runs.delete) and Open (ADR 0026).
const HISTORY = 'grid grid-cols-[18px_minmax(0,1fr)_28px] items-center gap-x-3.5 gap-y-1';
const WITHOUT_NAMES = 'sm:grid-cols-[18px_minmax(0,1fr)_160px_104px_28px]';
const WITH_NAMES = 'sm:grid-cols-[18px_minmax(0,1fr)_minmax(0,140px)_160px_104px_28px]';

export function RunHistory({ project, pipelineId, names, fields, title, toggle = false, emptyText, session }) {
  // The filters live in the address (?q=&state=&repository=&requestedFor=&branch=), so a reload, a
  // shared link and Back keep them; typing replaces the entry, once it settles.
  const [filters, setFilters] = useState(() => filtersFromSearch(location.search));
  const [bar, setBar] = useState(false);
  const [sheet, setSheet] = useState(false);
  const [leases, setLeases] = useState(null);
  const [removing, setRemoving] = useState(null);
  const [pins, setPins] = useState({});
  const applied = useDebounced(filters, 300);
  useEffect(() => {
    const search = searchWithFilters(location.search, applied);
    if (search !== location.search) history.replaceState(null, '', location.pathname + search + location.hash);
  }, [applied]);
  useEffect(() => {
    const back = () => setFilters(filtersFromSearch(location.search)); // Back or Forward between two filter states
    addEventListener('popstate', back);
    return () => removeEventListener('popstate', back);
  }, []);
  const [size, setSize] = useState([10, 50, 100].includes(settings.pageSize) ? settings.pageSize : 10);
  const base = `/api/runs?project=${encodeURIComponent(project)}${pipelineId ? `&pipelineId=${pipelineId}` : ''}${filterQuery(applied)}&limit=${size}`;
  const poll = usePoll(() => api(base), 15000, [base]);
  const [older, setOlder] = useState({ base, items: [], cursor: undefined });
  const more = useAction();
  const toast = useToast();
  useEffect(() => setPins({}), [poll.data]);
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
  const n = activeFilters(filters);
  const canRetain = session.can('runs.retain', project);
  const canDelete = session.can('runs.delete', project);
  const canCancel = session.can('runs.cancel', project);
  const cols = `${HISTORY} ${names ? WITH_NAMES : WITHOUT_NAMES}`;

  const retain = async (r) => {
    try {
      await api(`/api/runs/${r.id}/leases`, { method: 'POST', body: {} });
      setPins((p) => ({ ...p, [r.id]: true }));
      toast(`Retained ${r.buildNumber}`);
    } catch (e) {
      toast(e.message);
    }
  };
  // release finds the caller's pin in the run's leases, since the run item only says it holds one.
  const release = async (r) => {
    try {
      const all = await api(`/api/runs/${r.id}/leases`);
      const pin = myPin(all, session.me);
      if (!pin) return toast(`You hold no pin on ${r.buildNumber}.`);
      await api(`/api/runs/${r.id}/leases/${pin.id}`, { method: 'DELETE' });
      setPins((p) => ({ ...p, [r.id]: all.items.some((l) => l.kind === 'pin' && l.id !== pin.id) }));
      toast(`Released your pin on ${r.buildNumber}`);
    } catch (e) {
      toast(e.message);
    }
  };
  const cancel = async (r) => {
    try {
      await api(`/api/runs/${r.id}/cancel`, { method: 'POST' });
      toast(`Canceling ${r.buildNumber}`);
    } catch (e) {
      toast(e.message);
    }
    poll.reload(); // also after a 409: the run finished meanwhile
  };
  const menu = (r, pinned) => [
    canCancel && r.status !== 'completed' && !r.cancelRequested && { label: 'Cancel', danger: true, onSelect: () => cancel(r) },
    canRetain && r.status === 'completed' && { label: 'Retain', onSelect: () => retain(r) },
    canRetain && r.status === 'completed' && pinned && { label: 'Release my pin', onSelect: () => release(r) },
    { label: 'View retention leases', onSelect: () => setLeases(r) },
    canDelete && { label: 'Delete', danger: true, onSelect: () => setRemoving(r) },
    { label: 'Open', href: `/runs/${r.id}` },
  ].filter(Boolean);

  const filterFields = (cls) => <RunFilters project={project} filters={filters} onChange={setFilters} fields={fields} className={cls} />;
  const showBar = !toggle || bar || n > 0;
  return (
    <>
      <div className="mb-3.5 flex items-center justify-end gap-2 sm:hidden">
        <button type="button" onClick={() => setSheet(true)}>
          <PipeGlyph name="filter" />
          {n > 0 ? `Filters (${n})` : 'Filters'}
        </button>
      </div>
      {toggle && (
        <div className="mb-3.5 flex justify-end max-sm:hidden">
          <button type="button" className="icon" aria-label="Filter runs" aria-expanded={showBar} aria-pressed={showBar} onClick={() => setBar(!showBar)}>
            <PipeGlyph name="filter" />
          </button>
        </div>
      )}
      {showBar && <div className="mb-3.5 rounded-panel border border-rule bg-panel px-4 pt-3.5 shadow-card max-sm:hidden">{filterFields()}</div>}
      <Panel title={title} poll={poll} empty={(d) => d.items.length === 0} emptyText={n > 0 ? 'No run matches the filters.' : emptyText}>
        {(d) => (
          <>
            <div role="region" aria-label="Runs">
              <div aria-hidden="true" className={`${cols} ${HEAD}`}>
                <span />
                <span>Description</span>
                {names && <span>Pipeline</span>}
                <span>Stages</span>
                <span />
                <span />
              </div>
              <ul>
                {runs(d).map((r) => (
                  <RunRow key={r.id} run={r} names={names} cols={cols} pinned={pins[r.id] ?? r.pinned} items={menu(r, pins[r.id] ?? r.pinned)} />
                ))}
              </ul>
            </div>
            <div className="my-3.5 flex flex-wrap items-center gap-3">
              {next && (
                <button type="button" onClick={loadMore} disabled={more.busy}>
                  {more.busy && <Dots />}
                  Load more
                </button>
              )}
              <label className="ml-auto flex items-center gap-2 whitespace-nowrap text-sm text-ink-2">
                Rows per page
                <select value={size} onChange={(e) => setSize(Number(e.target.value))} aria-label="Rows per page">
                  {[10, 50, 100].map((s) => (
                    <option key={s} value={s}>
                      {s}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <Diagnostics error={more.error} />
          </>
        )}
      </Panel>
      {sheet && (
        <Dialog title="Filter runs" onClose={() => setSheet(false)}>
          {filterFields()}
        </Dialog>
      )}
      {leases && <LeasesDialog runId={leases.id} title={`Retention leases of ${leases.buildNumber}`} onClose={() => setLeases(null)} onChange={poll.reload} />}
      {removing && (
        <DeleteRun
          run={removing}
          onClose={(done) => {
            setRemoving(null);
            if (!done) return;
            setOlder((o) => ({ ...o, items: o.items.filter((x) => x.id !== removing.id) }));
            poll.reload();
          }}
        />
      )}
    </>
  );
}

// RunRow: the lamp, "#number • message", the trigger line with the commit and a pin when the run is
// retained, the stage strip, when and how long, and the row's menu.
function RunRow({ run: r, names, cols, pinned, items }) {
  return (
    <li className={`${cols} ${ROW}`}>
      <Status status={r.status} result={r.result} reason={r.waitingReason} compact size={18} />
      <span className="min-w-0">
        <a className={NAME} href={`/runs/${r.id}`}>
          {runTitle(r)}
        </a>
        <TriggerLine run={r}>
          <span className="ml-1 flex items-center gap-1">
            <PipeGlyph name="commit" size={14} />
            <span className="font-mono">{shortSha(r.sourceSha)}</span>
          </span>
          {pinned && (
            <span className="ml-1 flex items-center text-pin" title="Retained">
              <PipeGlyph name="pin" size={14} />
              <span className="sr-only">Retained</span>
            </span>
          )}
        </TriggerLine>
      </span>
      {names && <span className="truncate max-sm:hidden">{names.get(r.pipelineId) ?? <span className="text-ink-2">-</span>}</span>}
      <span className="min-w-0 max-sm:hidden">
        <StageStrip run={r} />
      </span>
      <span className="max-sm:col-start-2 max-sm:row-start-2">
        <WhenLine run={r} wrap />
      </span>
      <span className="max-sm:col-start-3 max-sm:row-span-2 max-sm:row-start-1">
        <OverflowMenu label={`More actions for run ${r.buildNumber}`} items={items} />
      </span>
    </li>
  );
}

// NewFolder makes a folder record by path; it exists before any pipeline uses it. The server
// answers the stored spelling, and a 400 or 409 shows in the dialog.
function NewFolder({ project, initial = '', onClose, onCreated }) {
  const [path, setPath] = useState(initial);
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/folders`, { method: 'POST', body: { path: path.trim() } }));
    if (res) onCreated(res.value?.path ?? path.trim());
  };
  return (
    <Dialog title="New folder" onClose={onClose} onSubmit={submit} submitLabel="Create folder" busy={act.busy} error={act.error}>
      <Field label="Path" hint={`Names separated by /, such as web/frontend, up to 8 levels. ${NAME_HINT}`}>
        <input required maxLength={255} value={path} onChange={(e) => setPath(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// RenameFolder renames the last segment of a folder. The parent stays put (it is a rename, not a
// move), so only the leaf name is editable; the server moves the records and pipelines in the folder.
function RenameFolder({ project, path, onClose, onRenamed }) {
  const parent = path.includes('/') ? path.slice(0, path.lastIndexOf('/') + 1) : '';
  const [name, setName] = useState(path.slice(parent.length));
  const act = useAction();
  const submit = async () => {
    const res = await act.run(() =>
      api(`/api/projects/${encodeURIComponent(project)}/folders?path=${encodeURIComponent(path)}`, { method: 'PATCH', body: { name: name.trim() } }),
    );
    if (res) onRenamed(res.value?.path ?? parent + name.trim());
  };
  return (
    <Dialog title={`Rename folder ${path}`} onClose={onClose} onSubmit={submit} submitLabel="Rename folder" busy={act.busy} error={act.error}>
      <Field label="Name" hint={parent ? `The new last name of the folder; it stays under ${parent.slice(0, -1)}. ${NAME_HINT}` : `The new folder name. ${NAME_HINT}`}>
        <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// EditPipeline, the editor page's Settings, changes the name, YAML path and default branch; a new
// path or branch makes the server read the file there again. A taken name (409) or a bad field
// (400) shows in the dialog.
export function EditPipeline({ project, pipeline, onClose, onSaved }) {
  const [name, setName] = useState(pipeline.name);
  const [yamlPath, setYamlPath] = useState(pipeline.yamlPath);
  const [defaultBranch, setDefaultBranch] = useState(pipeline.defaultBranch);
  const refs = usePoll(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}/ref-branches`), undefined, [project, pipeline.id]);
  const act = useAction();
  const toast = useToast();
  const submit = async () => {
    const body = { name: name.trim(), yamlPath: yamlPath.trim(), defaultBranch: defaultBranch.trim() };
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}/settings`, { method: 'PATCH', body }));
    if (!res) return;
    toast(`Saved ${body.name}`);
    onSaved();
    onClose();
  };
  return (
    <Dialog title={`Settings of ${pipeline.name}`} onClose={onClose} onSubmit={submit} submitLabel="Save" busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="YAML path" hint="Path of the pipeline file in the repository, any file name.">
        <input required maxLength={255} value={yamlPath} onChange={(e) => setYamlPath(e.target.value)} />
      </Field>
      <BranchSelect
        label="Default branch"
        value={defaultBranch}
        branches={refs.data?.branches ?? []}
        truncated={refs.data?.truncated}
        hint={`The status check stays minzo/${pipeline.statusName}.`}
        onChange={setDefaultBranch}
      />
    </Dialog>
  );
}

// DeletePipeline reads the pipeline's delete preview first: one without runs gets the plain
// confirmation; one with runs gets the danger dialog that lists the history it destroys and asks for
// the name, which unfinished runs and runs of other pipelines still reading its artifacts block. The
// force delete needs runs.delete at All scope too, so without it the dialog only says so. A preview
// that fails shows its error.
export function DeletePipeline({ project, pipeline, onClose }) {
  const toast = useToast();
  const session = useSession();
  const path = `/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}`;
  const preview = usePoll(() => api(`${path}/delete-preview`), undefined, [path]);
  const done = (ok) => {
    if (ok) toast(`Pipeline ${pipeline.name} deleted`);
    onClose(ok);
  };
  if (preview.loading) return <CheckingDelete title={`Delete pipeline ${pipeline.name}?`} label="Delete pipeline" onClose={onClose} />;
  const d = preview.data;
  if (!d) {
    return (
      <Dialog size="sm" title={`Delete pipeline ${pipeline.name}?`} onClose={() => onClose(false)} error={preview.error}>
        <p>What the delete would remove could not be read.</p>
      </Dialog>
    );
  }
  if (d.runs === 0) {
    return (
      <Confirm
        title={`Delete pipeline ${pipeline.name}?`}
        label="Delete pipeline"
        path={path}
        text={`The pipeline ${pipeline.name} goes, with its triggers and schedules.`}
        onClose={done}
      />
    );
  }
  if (session.scope('runs.delete', project) !== 'all') {
    return (
      <Dialog size="sm" title={`Delete pipeline ${pipeline.name}?`} onClose={() => onClose(false)}>
        <p>{`${pipeline.name} has ${d.runs === 1 ? '1 run' : `${d.runs} runs`}; deleting it with its history needs runs.delete for every run of the project, which you do not hold.`}</p>
      </Dialog>
    );
  }
  return (
    <DangerDelete
      title="Delete pipeline and all its history"
      name={pipeline.name}
      items={deletionItems(d, bytes)}
      blocker={pipelineDeletionBlocker(d)}
      path={path}
      label="Delete pipeline and history"
      onClose={done}
    />
  );
}

// Move changes the pipeline's folder (R64).
export function Move({ project, pipeline, pipelines, onClose, onMoved }) {
  const [folder, setFolder] = useState(pipeline.folder);
  const act = useAction();
  const toast = useToast();
  const submit = async () => {
    const res = await act.run(() => api(`/api/projects/${encodeURIComponent(project)}/pipelines/${pipeline.id}`, { method: 'PATCH', body: { folder } }));
    if (!res) return;
    toast(folder ? `Moved ${pipeline.name} to ${folder}` : `Moved ${pipeline.name} out of its folder`);
    onMoved();
    onClose();
  };
  return (
    <Dialog title={`Move ${pipeline.name}`} onClose={onClose} onSubmit={submit} submitLabel="Move pipeline" busy={act.busy} error={act.error}>
      <FolderPicker project={project} value={pipeline.folder} onChange={setFolder} pipelines={pipelines} />
    </Dialog>
  );
}
