// SPDX-License-Identifier: Apache-2.0
//
// Run (docs/web-ui.md section 6, design 5, plan R71-R73, R82-R86): the approvals banner, the header
// (status, "#number - commit message", the pipeline, Run new and an overflow menu with Cancel,
// Edit pipeline, Copy link, Retain and Delete), the retention banner, then two tabs. Summary holds the summary
// card, the errors, the Stages, Jobs and Graph sub-tabs (stage cards with rerun, the jobs and
// their log, or the stage and job graph of run/Graph.jsx), the Repositories table and the git status; Tests shows the published test runs and coverage
// (run/Tests.jsx); Environments lists the run's deployment jobs.
// The run, its timeline (every attempt once the run was rerun), its approvals and its leases poll
// together every 3 s until the run is final (KTD6, R74), then every 30 s while the tab is visible,
// and every 15 s while the run is parked on a person (waitingReason set, P5). Props: see the route table in app.jsx.
import { useRef, useState } from 'react';
import { Workflow } from 'lucide-react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { autoPick, banner, currentStages, finalFresh, myPin, pollMs, withAttempt } from '../lib/run.js';
import { statusOf } from '../lib/status.js';
import { navigate, useAction, usePageState, usePoll, useRunEvents } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { H1, ProjectLink } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { RunSkeleton } from '../ui/Skeleton.jsx';
import { Status } from '../ui/Status.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { useToast } from '../ui/Toast.jsx';
import { PAUSED, pipelinesOf } from './Pipelines.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { DeleteRun } from './run/DeleteRun.jsx';
import { Environments } from './run/Environments.jsx';
// import { PipelineGraph } from './run/Graph.jsx';
import { Jobs } from './run/Jobs.jsx';
import { Repositories } from './run/Repositories.jsx';
import { LeasesDialog, RetentionBanner } from './run/Retention.jsx';
import { Review } from './run/Review.jsx';
import { StageGraph } from './run/StageGraph.jsx';
import { Tests } from './run/Tests.jsx';
import { Errors, GitStatus, SummaryCard } from './run/Summary.jsx';

const TABS = [
  { id: 'summary', label: 'Summary' },
  { id: 'tests', label: 'Tests' },
  { id: 'environments', label: 'Environments' },
];
const VIEWS = [
  { id: 'stages', label: 'Stages' },
  { id: 'jobs', label: 'Jobs' },
  // { id: 'graph', label: 'Graph' }, // turned off, with the two commented lines below
];

// A new run id starts a fresh page: its own poll, picked log and dialogs.
export default function Run(props) {
  return <RunPage key={props.id} {...props} />;
}

function RunPage({ id, session, query }) {
  const last = useRef(null);
  const toast = useToast();
  // The server pushes "changed" while the run page is open, so the page re-reads only then; the poll
  // below is the backstop, and the full 3 s poll again whenever the stream is down.
  const streaming = useRunEvents(id, () => refresh());
  // shortcut: gitStatus is not refreshed after the run is final, so a status delivered later shows only on reload; poll it on its own if that matters (TD-85)
  const poll = usePoll(
    async (signal) => {
      if (finalFresh(last.current, Date.now())) return last.current; // final: read again only every 30 s, for a rerun or pin by someone else
      const run = await api(`/api/runs/${id}`, { signal });
      // Always read every attempt, so a stage rerun's earlier attempts (which do not bump the run's
      // own attempt) load too and their logs stay reachable; a run with no reruns returns the same
      // rows. currentStages keeps the shown timeline to the current attempt (ADR 0026).
      const all = await api(`/api/runs/${id}/timeline?attempts=all`, { signal });
      // R84: every approval of this run, pending and decided, through the run filter; null when the
      // caller may not read them, which runPollMs must not take for "none pending".
      const approvals = session.can('approvals.view', run.project) ? await allPages((u) => api(u, { signal }), `/api/approvals?runId=${id}`) : null;
      const leases = await api(`/api/runs/${id}/leases`, { signal });
      return (last.current = { run, timeline: currentStages(all), history: all.stages, approvals, leases, at: Date.now() });
    },
    // With the event stream, a 60 s backstop (10 s while a job waits for an agent); without it, P5:
    // 3 s while the run works, 15 s once it is parked on a person (runPollMs reads the last read run).
    pollMs(streaming, last.current?.run, last.current?.approvals, last.current?.timeline),
    [id],
  );
  // refresh reads the run again at once, also a final one: a rerun, a retain or a release changed it
  const refresh = () => {
    if (last.current) last.current = { ...last.current, stale: true };
    poll.reload();
  };
  const d = poll.data ?? last.current; // a reload keeps the page drawn
  const project = d?.run.project;
  const pipes = usePoll(() => project && pipelinesOf(project), null, [project]);
  const rid = d?.run.redeployOfRunId;
  const source = usePoll(() => rid && api(`/api/runs/${rid}`), null, [rid]);
  const [picked, setPicked] = usePageState('picked', null);
  const lastAuto = useRef(null); // the log stays open on the step it followed once the run ends
  const [tab, setTab] = usePageState('tab', 'summary');
  // A log anchor or a stage lamp (?stage=) opens the Jobs view, until the user chooses another.
  const [view, setView] = usePageState('view', /(^|[#&])step=/.test(location.hash) || query?.get('stage') ? 'jobs' : 'stages');
  const [dialog, setDialog] = useState(null); // 'queue', 'review', 'leases' or 'delete'
  const act = useAction();

  if (!d) {
    // the loading screen has the page's shape; a failed first read says so under the run's number
    if (!poll.error) return <RunSkeleton label={`Loading run ${id}`} />;
    return (
      <>
        <h1 className={`${H1} mb-[26px]`}>Run {id}</h1>
        <Panel poll={poll} />
      </>
    );
  }

  const { run, timeline, history, leases } = d;
  const approvals = d.approvals ?? []; // null: the user may not read them, the panels show none
  const can = (perm) => session.can(perm, run.project);
  const pipeline = pipes.data?.find((p) => p.id === run.pipelineId);
  const done = run.status === 'completed';
  const paused = pipeline?.enabled === false; // a disabled pipeline takes no new run
  // pick opens a log in the Jobs view: an error's step, a job from a stage card, or a tree row.
  const pick = (p) => {
    setPicked({ ...p, at: Date.now() });
    setTab('summary');
    setView('jobs');
  };
  const auto = autoPick(timeline);
  if (auto) lastAuto.current = auto;
  // A stage lamp's link opens that stage's first job, until the user picks another.
  const lamped = timeline.stages.find((s) => s.name === query?.get('stage'))?.jobs.flatMap((j) => j.dispatches)[0];
  const sel = picked ?? (lamped && { dispatchId: lamped.id, seq: null }) ?? auto ?? lastAuto.current;
  const waiting = banner(approvals);
  const pin = myPin(leases, session.me.id);

  const call = async (path, method, then) => {
    const res = await act.run(() => api(path, { method }));
    if (res) then(res.value);
  };
  const cancel = () => call(`/api/runs/${id}/cancel`, 'POST', refresh);
  const retain = () => call(`/api/runs/${id}/leases`, 'POST', () => (toast('Run retained'), refresh()));
  const release = () => call(`/api/runs/${id}/leases/${pin.id}`, 'DELETE', () => (toast('Pin released'), refresh()));
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(`${location.origin}/runs/${id}`);
      toast('Link copied');
    } catch {
      toast('The browser did not allow copying. Copy the address from the bar.');
    }
  };

  const items = [];
  if (!done && can('runs.cancel')) items.push({ label: 'Cancel', danger: true, onSelect: cancel });
  if (can('pipelines.edit')) items.push({ label: 'Edit pipeline', href: projectPath(run.project, `/pipelines/${run.pipelineId}/edit`) });
  items.push({ label: 'Copy link', onSelect: copy });
  if (pin?.releasable) items.push({ label: 'Release my pin', onSelect: release });
  else if (!pin && done && can('runs.retain')) items.push({ label: 'Retain', onSelect: retain });
  if (can('runs.delete')) items.push({ label: 'Delete', danger: true, onSelect: () => setDialog('delete') });

  const b = 'font-semibold text-ink';
  const { lamp } = statusOf(run);
  return (
    <>
      {waiting && (
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-ctl bg-wait-tint px-3.5 py-[11px] text-wait">
          <div className="flex min-w-0 items-center gap-2.5">
            <Icon name="held" />
            <p className="font-semibold">{waiting.text}</p>
          </div>
          {waiting.review && (
            <button type="button" className="primary" onClick={() => setDialog('review')}>
              Review
            </button>
          )}
        </div>
      )}
      <header className="mb-5">
        <ProjectLink project={run.project} />
        <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
          <div className="flex min-w-0 flex-[1_1_420px] items-start gap-3">
            <a
              className="grid size-[38px] shrink-0 place-items-center rounded-full text-ink no-underline hover:bg-tint"
              href={projectPath(run.project, `/pipelines/${run.pipelineId}`)}
              aria-label={`Back to ${pipeline?.name ?? 'the pipeline'}`}
            >
              <Glyph name="back" size={20} />
            </a>
            <span className="mt-1 max-sm:mt-0.5">
              <Icon name={lamp} size={30} />
            </span>
            <div className="min-w-0">
              <h1 className={`${H1} [overflow-wrap:anywhere]`}>{runTitle(run)}</h1>
              <div className="mt-2 flex flex-wrap items-center gap-x-[18px] gap-y-1.5 text-sm text-ink-2">
                <a className={`${b} inline-flex items-center gap-1.5 no-underline hover:underline`} href={projectPath(run.project, `/pipelines/${run.pipelineId}`)}>
                  <Workflow size={15} strokeWidth={1.5} aria-hidden="true" />
                  {pipeline?.name ?? 'Pipeline'}
                </a>
                <span className="inline-flex items-center gap-2">
                  <Status status={run.status} result={run.result} reason={run.waitingReason} />
                  {run.attempt > 1 && <b className={b}>Attempt {run.attempt}</b>}
                </span>
                {rid && (
                  <a className={b} href={`/runs/${rid}`}>
                    Redeploy of {source.data ? runTitle(source.data) : `run ${rid}`}
                  </a>
                )}
              </div>
            </div>
          </div>
          <div className="flex items-center gap-2">
            {pipeline && can('runs.queue') && (
              <button type="button" className="primary" disabled={paused} title={paused ? PAUSED : undefined} onClick={() => setDialog('queue')}>
                Run new
              </button>
            )}
            <OverflowMenu label="More actions for this run" items={items} />
          </div>
        </div>
        <Diagnostics error={act.error} />
      </header>
      <RetentionBanner leases={leases} onView={() => setDialog('leases')} />
      <Tabs label="Run details" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'summary' ? (
        <>
          <SummaryCard run={run} />
          <Errors run={run} timeline={timeline} onOpen={pick} />
          <section aria-label="Stages and jobs" className="mt-5 rounded-panel border border-rule bg-panel shadow-card">
            <div className="border-b border-rule px-4 pt-3 [&>div]:mb-3">
              <Tabs label="Summary view" tabs={VIEWS} value={view} onChange={setView} />
            </div>
            <div className="p-5 max-sm:p-3">
              {/* view === 'graph' ? (
                run.plan ? <PipelineGraph plan={run.plan} timeline={timeline} onJob={pick} /> : <p className="text-ink-2">This run has no plan, so it has no graph.</p>
              ) : */}
              {view === 'stages' ? (
                run.plan ? (
                  <StageGraph
                    plan={run.plan}
                    timeline={timeline}
                    history={history}
                    focus={query?.get('stage')}
                    approvals={approvals}
                    artifacts={run.artifacts}
                    onJob={pick}
                    onReview={() => setDialog('review')}
                    rerun={{ runId: run.id, runDone: done, allowed: can('runs.rerun'), onDone: refresh }}
                  />
                ) : (
                  <p className="text-ink-2">This run has no plan, so it has no stages.</p>
                )
              ) : (
                <Jobs
                  run={run}
                  timeline={withAttempt(timeline, history, sel?.dispatchId)}
                  history={history}
                  picked={sel}
                  onPick={pick}
                  pipeline={pipeline?.name}
                  onBack={() => setView('stages')}
                  onArtifacts={() => (setView('stages'), window.scrollTo({ top: 0 }))}
                />
              )}
            </div>
          </section>
          <Repositories run={run} />
          <GitStatus run={run} />
        </>
      ) : tab === 'tests' ? (
        <Tests run={run} />
      ) : (
        <Environments run={run} timeline={timeline} />
      )}
      {dialog === 'queue' && (
        <QueueDialog project={run.project} pipeline={pipeline} from={{ branch: run.sourceBranch, parameters: run.parameters ?? {} }} onClose={() => setDialog(null)} />
      )}
      {dialog === 'review' && <Review project={run.project} approvals={approvals} onClose={() => setDialog(null)} onDecided={poll.reload} />}
      {dialog === 'leases' && <LeasesDialog runId={run.id} title={runTitle(run)} onClose={() => setDialog(null)} onChange={refresh} />}
      {dialog === 'delete' && (
        <DeleteRun
          run={run}
          onClose={(done) => {
            setDialog(null);
            if (done) navigate(projectPath(run.project, `/pipelines/${run.pipelineId}`));
          }}
        />
      )}
    </>
  );
}
