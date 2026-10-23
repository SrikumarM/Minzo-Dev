// SPDX-License-Identifier: Apache-2.0
//
// Pipeline (docs/web-ui.md section 5): one pipeline's settings, Run pipeline and its run history.
// Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { usePoll } from '../hooks.js';
import { Panel } from '../ui/Panel.jsx';
import { QueueDialog } from './QueueDialog.jsx';
import { RunHistory } from './Pipelines.jsx';

// shortcut: no single-pipeline GET, so the page finds the pipeline in the project's list; read it alone once the API has GET /api/projects/{p}/pipelines/{id} (TD-84)
// shortcut: no Edit action, so connection, branch, YAML path and status name cannot change here; add Edit with the PATCH route (A6) (TD-79)
export default function Pipeline({ project, id, session }) {
  const list = usePoll(() => allPages(api, `/api/projects/${encodeURIComponent(project)}/pipelines`), null, [project, id]);
  const [queueing, setQueueing] = useState(false);
  const p = list.data?.find((x) => x.id === id);
  const run = p && session.can('runs.queue', project) && (
    <button type="button" className="primary" onClick={() => setQueueing(true)}>
      Run pipeline
    </button>
  );
  return (
    <>
      <div className="page-head">
        <h1>{p?.name ?? 'Pipeline'}</h1>
        {run}
      </div>
      <div className="sheet">
        <Panel poll={list} empty={() => !p} emptyText={`No pipeline ${id} in ${project}.`}>
          {() => (
            <>
              <dl className="facts">
                <div>
                  <dt>Connection</dt>
                  <dd>{p.connection}</dd>
                </div>
                <div>
                  <dt>Repository</dt>
                  <dd className="wrap">{p.repo}</dd>
                </div>
                <div>
                  <dt>Default branch</dt>
                  <dd>{p.defaultBranch}</dd>
                </div>
                <div>
                  <dt>YAML path</dt>
                  <dd className="wrap">{p.yamlPath}</dd>
                </div>
                <div>
                  <dt>Status check</dt>
                  <dd>ci/{p.statusName}</dd>
                </div>
              </dl>
              {p.rulesError && <p className="warn facts-warn">The pipeline file on {p.defaultBranch} could not be read: {p.rulesError}</p>}
            </>
          )}
        </Panel>
        {p && <RunHistory project={project} pipelineId={id} title="Run history" emptyText={`No run of ${p.name} yet.`} />}
      </div>
      {queueing && <QueueDialog project={project} pipeline={p} onClose={() => setQueueing(false)} />}
    </>
  );
}
