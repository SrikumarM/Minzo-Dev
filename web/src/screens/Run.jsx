// SPDX-License-Identifier: Apache-2.0
//
// Run (docs/web-ui.md section 6, plan R71-R73, R82-R86): the approvals banner with Review, the
// header (the run title, a facts line, Cancel, Redeploy and Run new), the stage track, then the
// Summary tab (errors, repositories, parameters, artifacts, git status) and the Jobs tab (the jobs
// pane beside the log viewer). The run, its timeline and its approvals poll together every 5 s
// until the run is final (KTD6, R74). Props: see the route table in app.jsx.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { autoPick, banner, canRedeploy, locate, shortBranch } from '../lib/run.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { LogViewer } from '../logstream.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { H1, ProjectLink } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Status } from '../ui/Status.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { pipelinesOf } from './Pipelines.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { Jobs } from './run/Jobs.jsx';
import { Review } from './run/Review.jsx';
import { StageGraph } from './run/StageGraph.jsx';
import { Summary } from './run/Summary.jsx';

const TABS = [
  { id: 'summary', label: 'Summary' },
  { id: 'jobs', label: 'Jobs' },
];

// A new run id starts a fresh page: its own poll, picked log and dialogs.
export default function Run(props) {
  return <RunPage key={props.id} {...props} />;
}

function RunPage({ id, session }) {
  const last = useRef(null);
  // shortcut: gitStatus is not refreshed after the run is final, so a status delivered later shows only on reload; poll it on its own if that matters (TD-85)
  const poll = usePoll(
    async () => {
      if (last.current?.run.status === 'completed') return last.current; // final: nothing changes, so no call
      const run = await api(`/api/runs/${id}`);
      const timeline = await api(`/api/runs/${id}/timeline`); // read after the run, so a final run gets its final timeline
      // R84: every approval of this run, pending and decided, through the run filter.
      const approvals = session.can('approvals.view', run.project) ? await allPages(api, `/api/approvals?runId=${id}`) : [];
      return (last.current = { run, timeline, approvals });
    },
    5000,
    [id],
  );
  const d = poll.data ?? last.current; // a reload keeps the page drawn
  const project = d?.run.project;
  const pipes = usePoll(() => project && pipelinesOf(project), null, [project]);
  const rid = d?.run.redeployOfRunId;
  const source = usePoll(() => rid && api(`/api/runs/${rid}`), null, [rid]);
  const [picked, setPicked] = useState(null);
  const lastAuto = useRef(null); // the log stays open on the step it followed once the run ends
  const [tab, setTab] = useState('summary');
  const [queueing, setQueueing] = useState(false);
  const [reviewing, setReviewing] = useState(false);
  const act = useAction();

  if (!d) {
    return (
      <>
        <h1 className={`${H1} mb-[26px]`}>Run {id}</h1>
        <Panel poll={poll} />
      </>
    );
  }

  const { run, timeline, approvals } = d;
  const can = (perm) => session.can(perm, run.project);
  const pipeline = pipes.data?.find((p) => p.id === run.pipelineId);
  // pick opens a log in the Jobs tab: an error's step, a job from a stage card, or a tree row.
  const pick = (p) => {
    setPicked({ ...p, at: Date.now() });
    setTab('jobs');
  };
  const auto = autoPick(timeline);
  if (auto) lastAuto.current = auto;
  const sel = picked ?? auto ?? lastAuto.current;
  const open = sel && locate(timeline, sel);
  const waiting = banner(approvals);

  const cancel = async () => {
    if (await act.run(() => api(`/api/runs/${id}/cancel`, { method: 'POST' }))) poll.reload();
  };
  const redeploy = async () => {
    const res = await act.run(() => api(`/api/runs/${id}/redeploy`, { method: 'POST' }));
    if (res) navigate(`/runs/${res.value.id}`);
  };

  const b = 'font-semibold text-ink';
  return (
    <>
      {waiting && (
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-ctl bg-wait-tint px-3.5 py-[11px] text-wait">
          <div className="flex min-w-0 items-center gap-2.5">
            <Icon name="held" />
            <p className="font-semibold">{waiting.text}</p>
          </div>
          {waiting.review && (
            <button type="button" className="primary" onClick={() => setReviewing(true)}>
              Review
            </button>
          )}
        </div>
      )}
      <header className="mb-[30px]">
        <ProjectLink project={run.project} />
        <div className="flex flex-wrap items-start justify-between gap-4">
          <h1 className={`${H1} min-w-0 flex-[1_1_420px] [overflow-wrap:anywhere]`}>{runTitle(run)}</h1>
          <div className="flex flex-wrap gap-2">
            {run.status !== 'completed' && can('runs.cancel') && (
              <button type="button" className="danger" onClick={cancel} disabled={act.busy}>
                Cancel
              </button>
            )}
            {canRedeploy(run) && can('runs.redeploy') && (
              <button type="button" onClick={redeploy} disabled={act.busy}>
                Redeploy
              </button>
            )}
            {pipeline && can('runs.queue') && (
              <button type="button" onClick={() => setQueueing(true)}>
                Run new
              </button>
            )}
          </div>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-x-[22px] gap-y-1.5 text-sm text-ink-2">
          <Status status={run.status} result={run.result} reason={run.waitingReason} />
          <a className={b} href={projectPath(run.project, `/pipelines/${run.pipelineId}`)}>
            {pipeline?.name ?? 'Pipeline'}
          </a>
          <span>
            {run.reason}
            {run.requestedBy && (
              <>
                {' '}
                by <b className={b}>{run.requestedBy}</b>
              </>
            )}
          </span>
          <span className="inline-flex items-center gap-1.5">
            <Glyph name="branch" size={14} />
            <b className={b}>{shortBranch(run.sourceBranch)}</b>
            <span className="font-mono text-xs" title={run.sourceSha}>
              {run.sourceSha.slice(0, 7)}
            </span>
          </span>
          {run.startedAt ? (
            <span>
              Started <Time iso={run.startedAt} />, <b className={b}><Duration start={run.startedAt} end={run.finishedAt} /></b>
            </span>
          ) : (
            <span>
              Queued <Time iso={run.createdAt} />
            </span>
          )}
          {rid && (
            <a className={b} href={`/runs/${rid}`}>
              Redeploy of {source.data ? runTitle(source.data) : `run ${rid}`}
            </a>
          )}
        </div>
        <Diagnostics error={act.error} />
      </header>
      {run.plan && (
        <Panel title="Stages" className="mb-[34px]">
          <StageGraph plan={run.plan} timeline={timeline} approvals={approvals} artifacts={run.artifacts} onJob={pick} />
        </Panel>
      )}
      <Tabs label="Run details" tabs={TABS} value={tab} onChange={setTab} />
      {tab === 'summary' ? (
        <Panel poll={{ ...poll, data: d }}>{() => <Summary run={run} timeline={timeline} onOpen={pick} />}</Panel>
      ) : (
        <div className="grid min-h-[380px] overflow-hidden rounded-panel border border-rule bg-panel shell:grid-cols-[minmax(250px,340px)_minmax(0,1fr)]">
          <Panel title="Jobs" className="max-h-[560px] overflow-y-auto border-b border-rule py-3 max-shell:max-h-[300px] shell:border-r shell:border-b-0 [&>header]:px-4">
            <Jobs timeline={timeline} picked={sel} onPick={pick} />
          </Panel>
          {open ? (
            <LogViewer key={open.dispatch.id} dispatch={open.dispatch} path={open.path} target={picked?.dispatchId === open.dispatch.id ? picked : null} />
          ) : (
            <Panel title="Log" className="bg-log px-4 py-3 text-log-ink">
              <p className="py-10 text-log-dim">Select a step or a dispatch to read its log.</p>
            </Panel>
          )}
        </div>
      )}
      {queueing && (
        <QueueDialog
          project={run.project}
          pipeline={pipeline}
          from={{ branch: run.sourceBranch, parameters: run.parameters ?? {} }}
          onClose={() => setQueueing(false)}
        />
      )}
      {reviewing && <Review project={run.project} approvals={approvals} onClose={() => setReviewing(false)} onDecided={poll.reload} />}
    </>
  );
}
