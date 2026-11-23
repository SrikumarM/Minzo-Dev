// SPDX-License-Identifier: Apache-2.0
//
// The New pipeline wizard (ADR 0026, docs/web-ui.md): four steps on one page, Connect, Select,
// Configure and Review. The address holds the state (step, connection, repo, branch, template,
// path) so Back and reload work; app.jsx shows this screen only to a user who may create pipelines
// here. Props: see the route table in app.jsx.
import { useEffect, useRef } from 'react';
import { api } from '../lib/api.js';
import { allPages } from '../lib/dashboard.js';
import { projectPath } from '../lib/router.js';
import { STEPS, build, choose, guard, parse } from '../lib/wizard.js';
import { navigate, usePoll } from '../hooks.js';
import Configure from './wizard/Configure.jsx';
import Connect from './wizard/Connect.jsx';
import Repos from './wizard/Repos.jsx';
import Review from './wizard/Review.jsx';
import { Heading, LIST, StepBar } from './wizard/parts.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { ListSkeleton } from '../ui/Skeleton.jsx';

export default function NewPipeline({ project, query, session }) {
  const enc = encodeURIComponent(project);
  const base = projectPath(project, '/pipelines/new');
  // The connections and the kinds load once; a connection in the address that is not one of the
  // project's git connections counts as not chosen.
  const data = usePoll(async () => {
    const [kinds, conns, pipelines] = await Promise.all([api('/api/connection-kinds'), allPages(api, `/api/connections?project=${enc}`), allPages(api, `/api/projects/${enc}/pipelines`)]);
    const git = kinds.items.filter((k) => k.git);
    return { kinds: kinds.items, conns: conns.filter((c) => c.project === project && git.some((k) => k.kind === c.kind)), pipelines };
  }, null, [project]);

  const asked = parse(query);
  const conn = data.data?.conns.find((c) => c.name === asked.connection);
  const state = data.data && asked.connection && !conn ? choose(asked, { connection: '' }) : asked;
  const step = guard(state);
  const go = (patch, replace = false) => navigate(base + build(choose({ ...state, step }, patch)), { replace });

  // An address that asks for more than is chosen, or names a connection that is gone, is corrected.
  useEffect(() => {
    if (data.data && (step !== asked.step || state !== asked)) navigate(base + build({ ...state, step }), { replace: true });
  }, [data.data, step, asked.step, asked.connection]);

  const heading = useRef(null);
  const first = useRef(true);
  useEffect(() => {
    if (first.current) return void (first.current = false);
    heading.current?.focus({ preventScroll: true });
  }, [step]);

  const title = STEPS.find((s) => s.id === step).title;
  const here = base + build({ ...state, step });
  let body;
  if (data.error) {
    body = (
      <>
        <Diagnostics error={data.error} />
        <button type="button" onClick={data.reload}>
          Retry
        </button>
      </>
    );
  } else if (!data.data) {
    body = (
      <div className={LIST}>
        <ListSkeleton />
      </div>
    );
  } else if (step === 'connect') {
    body = <Connect project={project} conns={data.data.conns} kinds={data.data.kinds} here={here} mayAdd={session.can('connections.create', project)} onPick={(c) => go({ connection: c.name, step: 'select' })} />;
  } else if (step === 'select') {
    body = (
      <Repos
        project={project}
        conn={conn}
        conns={data.data.conns}
        state={state}
        onConnection={(name) => go({ connection: name })}
        onPick={(repo, branch) => go({ repo, branch, step: 'configure' })}
      />
    );
  } else if (step === 'configure') {
    body = <Configure project={project} state={state} onBranch={(branch) => go({ branch }, true)} onTemplate={(template) => go({ template, step: 'review' })} onExisting={(path) => go({ template: 'existing', path, step: 'review' })} />;
  } else {
    body = <Review project={project} state={state} pipelines={data.data.pipelines} mayQueue={session.can('runs.queue', project)} onBranch={(branch) => go({ branch }, true)} />;
  }
  return (
    <>
      <StepBar step={step} onGo={(id) => go({ step: id })} />
      <Heading ref={heading} title={title} />
      {body}
    </>
  );
}
