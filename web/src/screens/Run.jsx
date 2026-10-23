// SPDX-License-Identifier: Apache-2.0
//
// Run (docs/web-ui.md section 6): the header with Cancel, Redeploy and Run new, the summary, the
// track, and the jobs tree beside the log viewer. The run and its timeline poll together every 5 s
// until the run is final (KTD6). Props: see the route table in app.jsx.
import { useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { autoPick, canRedeploy, locate } from '../lib/run.js';
import { statusOf } from '../lib/status.js';
import { navigate, useAction, usePoll } from '../hooks.js';
import { LogViewer } from '../logstream.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Icon } from '../ui/Icon.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Duration, Time } from '../ui/Time.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { Jobs } from './run/Jobs.jsx';
import { StageGraph } from './run/StageGraph.jsx';
import { Summary } from './run/Summary.jsx';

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
      // No runId filter on the server (TD-81): the browser keeps this run's approvals.
      const gated = timeline.stages.some((s) => s.waitingReason === 'approval');
      const approvals = gated ? (await allPages(api, '/api/approvals?status=pending')).filter((a) => a.runId === id) : [];
      return (last.current = { run, timeline, approvals });
    },
    5000,
    [id],
  );
  const d = poll.data ?? last.current; // a reload keeps the page drawn
  const project = d?.run.project;
  const pipes = usePoll(() => project && allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`), null, [project]);
  const rid = d?.run.redeployOfRunId;
  const source = usePoll(() => rid && api(`/api/runs/${rid}`), null, [rid]);
  const [picked, setPicked] = useState(null);
  const lastAuto = useRef(null); // the log stays open on the step it followed once the run ends
  const [queueing, setQueueing] = useState(false);
  const act = useAction();

  if (!d) {
    return (
      <>
        <h1>Run {id}</h1>
        <div className="sheet">
          <Panel title="Summary" poll={poll} />
        </div>
      </>
    );
  }

  const { run, timeline, approvals } = d;
  const can = (perm) => session.can(perm, run.project);
  const pipeline = pipes.data?.find((p) => p.id === run.pipelineId);
  const { label, lamp } = statusOf(run);
  const pick = (p) => setPicked({ ...p, at: Date.now() });
  const auto = autoPick(timeline);
  if (auto) lastAuto.current = auto;
  const sel = picked ?? auto ?? lastAuto.current;
  const open = sel && locate(timeline, sel);

  const cancel = async () => {
    if (await act.run(() => api(`/api/runs/${id}/cancel`, { method: 'POST' }))) poll.reload();
  };
  const redeploy = async () => {
    const res = await act.run(() => api(`/api/runs/${id}/redeploy`, { method: 'POST' }));
    if (res) navigate(`/runs/${res.value.id}`);
  };

  return (
    <>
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
        <p className="run-meta">
          <a href={projectPath(run.project, `/pipelines/${run.pipelineId}`)}>{pipeline?.name ?? 'Pipeline'}</a>, {run.reason}
          {run.requestedBy && ` by ${run.requestedBy}`}, {run.sourceBranch} <span className="mono">{run.sourceSha.slice(0, 7)}</span>,{' '}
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
            <a href={`/runs/${rid}`}>Redeploy of {source.data?.buildNumber ?? `run ${rid}`}</a>
          </p>
        )}
        <div className="run-error">
          <Diagnostics error={act.error} />
        </div>
      </header>
      <div className="sheet">
        <Panel title="Summary" poll={{ ...poll, data: d }}>
          {() => <Summary run={run} timeline={timeline} onOpen={(e) => pick(e)} />}
        </Panel>
        {run.plan && (
          <Panel title="Stages">
            <StageGraph plan={run.plan} timeline={timeline} approvals={approvals} onDecided={poll.reload} />
          </Panel>
        )}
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
      </div>
      {queueing && (
        <QueueDialog
          project={run.project}
          pipeline={pipeline}
          from={{ branch: run.sourceBranch, parameters: run.parameters ?? {} }}
          onClose={() => setQueueing(false)}
        />
      )}
    </>
  );
}
