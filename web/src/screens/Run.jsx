// SPDX-License-Identifier: Apache-2.0
//
// Run (docs/web-ui.md section 6, plan R71-R73, R82-R86): the approvals banner with Review, the
// header with Cancel, Redeploy and Run new, the stage track, then the Summary tab (errors,
// repositories, parameters, artifacts, git status) and the Jobs tab (the jobs tree beside the log
// viewer). The run, its timeline and its approvals poll together every 5 s until the run is final
// (KTD6, R74). Props: see the route table in app.jsx.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { runTitle } from '../lib/pipelines.js';
import { projectPath } from '../lib/router.js';
import { autoPick, banner, canRedeploy, locate, shortBranch } from '../lib/run.js';
import { statusOf } from '../lib/status.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { LogViewer } from '../logstream.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Icon } from '../ui/Icon.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { pipelinesOf } from './Pipelines.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { Jobs } from './run/Jobs.jsx';
import { Review } from './run/Review.jsx';
import { StageGraph } from './run/StageGraph.jsx';
import { Summary } from './run/Summary.jsx';
import './delivery.css';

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
        <h1>Run {id}</h1>
        <Panel className="flat" poll={poll} />
      </>
    );
  }

  const { run, timeline, approvals } = d;
  const can = (perm) => session.can(perm, run.project);
  const pipeline = pipes.data?.find((p) => p.id === run.pipelineId);
  const { label, lamp } = statusOf(run);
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

  return (
    <>
      {waiting && (
        <div className="run-banner">
          <Icon name="held" />
          <p>{waiting.text}</p>
          {waiting.review && (
            <button type="button" className="primary" onClick={() => setReviewing(true)}>
              Review
            </button>
          )}
        </div>
      )}
      <header className="run-head">
        <div className="run-title">
          <h1>
            <Icon name={lamp} />
            {run.buildNumber}
          </h1>
          <span className="run-state">{label}</span>
        </div>
        <div className="run-actions">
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
        {run.sourceMessage && <p className="run-message">{run.sourceMessage}</p>}
        <p className="run-meta">
          <a href={projectPath(run.project, `/pipelines/${run.pipelineId}`)}>{pipeline?.name ?? 'Pipeline'}</a>, {run.reason}
          {run.requestedBy && ` by ${run.requestedBy}`}, {shortBranch(run.sourceBranch)} <span className="mono">{run.sourceSha.slice(0, 7)}</span>,{' '}
          {run.startedAt ? (
            <>
              started <Time iso={run.startedAt} />, <Duration start={run.startedAt} end={run.finishedAt} />
            </>
          ) : (
            <>
              queued <Time iso={run.createdAt} />
            </>
          )}
        </p>
        {rid && (
          <p className="run-meta">
            <a href={`/runs/${rid}`}>Redeploy of {source.data ? runTitle(source.data) : `run ${rid}`}</a>
          </p>
        )}
        <div className="run-error">
          <Diagnostics error={act.error} />
        </div>
      </header>
      {run.plan && (
        <Panel title="Stages" className="flat track-panel">
          <StageGraph plan={run.plan} timeline={timeline} approvals={approvals} artifacts={run.artifacts} onJob={pick} />
        </Panel>
      )}
      <div className="view-tabs">
        <Tabs label="Run details" tabs={TABS} value={tab} onChange={setTab} />
      </div>
      {tab === 'summary' ? (
        <Panel className="flat" poll={{ ...poll, data: d }}>
          {() => <Summary run={run} timeline={timeline} onOpen={pick} />}
        </Panel>
      ) : (
        <div className="run-work">
          <Panel title="Jobs" className="jobs-panel">
            <Jobs timeline={timeline} picked={sel} onPick={pick} />
          </Panel>
          {open ? (
            <LogViewer key={open.dispatch.id} dispatch={open.dispatch} path={open.path} target={picked?.dispatchId === open.dispatch.id ? picked : null} />
          ) : (
            <Panel title="Log" className="log-panel">
              <p className="muted">Select a step or a dispatch to read its log.</p>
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
