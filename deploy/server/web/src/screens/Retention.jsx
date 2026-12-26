// SPDX-License-Identifier: Apache-2.0
//
// Retention (docs/web-ui.md, ADR 0037): the policy of a level (the global default, a project, a
// pipeline) as a form whose empty fields inherit, the dry run that lists the runs the policy
// would delete now, and, for a project, the storage it uses. PolicyPanel is shared by the project
// screen, the global default screen (Administration) and the pipeline edit screen.
// Props: see the route table in app.jsx.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { FIELDS, describe, inheritWord, previewSentence, toBody, toForm } from '../lib/retention.js';
import { bytes } from '../lib/run.js';
import { projectPath } from '../lib/router.js';
import { useAction, usePoll } from '../hooks.js';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Tabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';

const KEPT =
  'Pinned runs, an environment’s current deployment and its newest kept releases, redeploy sources, runs another run uses, unfinished runs and the newest successful run of a pipeline are always kept.';

// prodMax caps the "Production environments keep" field (ADR 0061).
const prodMax = 1000;

// parseProd reads the prod-releases field: {value} with null for empty, or {error}. 0 is off, not
// "no limit", so it has its own parser rather than joining the shared policy FIELDS.
function parseProd(text) {
  const t = String(text ?? '').trim();
  if (t === '') return { value: null };
  const n = Number(t);
  if (!Number.isInteger(n) || n < 0 || n > prodMax) return { error: `Production environments keep must be a whole number from 0 to ${prodMax}, or empty to inherit.` };
  return { value: n };
}

const RETENTION_TABS = [
  { id: 'policy', label: 'Policy' },
  { id: 'storage', label: 'Storage' },
];

export default function Retention({ project, session }) {
  const base = `/api/projects/${encodeURIComponent(project)}/retention`;
  const data = usePoll(() => api(base), null, [project]);
  const [tab, setTab] = useState('policy');
  return (
    <>
      <PageHeader title="Retention" description={`How long ${project} keeps finished runs and its build cache, and what it stores now.`} />
      <Tabs label="Retention views" tabs={RETENTION_TABS} value={tab} onChange={setTab} />
      {tab === 'storage' ? (
        <Panel title="Storage" poll={data} empty={(d) => d.pipelines.length === 0} emptyText={`${project} has no pipelines yet.`}>
          {(d) => <Usage project={project} d={d} />}
        </Panel>
      ) : (
        <PolicyPanel
          title="Project policy"
          base={base}
          canEdit={session.can('retention.edit', project)}
          clearable
          prodReleases
          intro="Leave a field empty to inherit it from the default policy. 0 means no limit."
          onSaved={data.reload}
        />
      )}
    </>
  );
}

// RetentionDefault is the global default policy, under Organization; a holder of
// retentiondefaults.view reads it, only a holder of retentiondefaults.edit changes it.
export function RetentionDefault({ session, embedded }) {
  const info = usePoll(() => api('/api/retention/default'), null, []);
  const s = info.data?.settings;
  const canEdit = session.can('retentiondefaults.edit');
  return (
    <>
      {!embedded && <PageHeader title="Data retention defaults" description="The policy every project and pipeline inherits until it sets its own." />}
      <PolicyPanel title="Default policy" base="/api/retention/default" canEdit={canEdit} canPreview={canEdit} prodReleases intro="Runs are kept for ever until a limit is set here or in a project. 0 means no limit." />
      {s && (
        <Panel title="Log retention" className="mt-9">
          <LogRetentionForm days={s.logRetentionDays} canEdit={canEdit} onSaved={info.reload} />
        </Panel>
      )}
      {s && (
        <Panel title="Artifact retention" className="mt-9">
          <ArtifactRetentionForm key={`${s.artifactRetentionDays}/${s.artifactKeepRuns}`} days={s.artifactRetentionDays} keepRuns={s.artifactKeepRuns} canEdit={canEdit} onSaved={info.reload} />
        </Panel>
      )}
    </>
  );
}

// LogRetentionForm sets how long the log lines of finished runs are kept (PUT /api/retention/logs).
// 0 keeps them for ever. It trims the logs of runs a policy keeps, so it bounds the biggest growing
// table on an install that keeps its runs.
function LogRetentionForm({ days, canEdit, onSaved }) {
  const [text, setText] = useState(String(days));
  const save = useAction();
  const toast = useToast();
  const n = Number(text.trim());
  const error = text.trim() === '' || !Number.isInteger(n) || n < 0 || n > 3650 ? 'Enter a whole number of days from 0 to 3650. 0 keeps log lines for ever.' : null;
  const submit = async (e) => {
    e.preventDefault();
    if (error || !(await save.run(() => api('/api/retention/logs', { method: 'PUT', body: { logRetentionDays: n } })))) return;
    toast(n === 0 ? 'Log lines are now kept for ever' : `Log lines are purged after ${n} days`);
    onSaved();
  };
  return (
    <form onSubmit={submit} noValidate>
      <p className="mb-3.5 max-w-[64ch] text-ink-2">
        The log lines of a finished run are purged this many days after it finishes, even when the run itself is kept. 0 keeps them for ever. Until set here, it follows MZ_LOG_RETENTION_DAYS.
      </p>
      <div className="max-w-[64ch]">
        <Field label="Purge log lines after" hint="days">
          <input type="text" inputMode="numeric" disabled={!canEdit} value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
      </div>
      <p className="mb-1 max-w-[64ch]" role="status">
        {error ? <span className="text-bad">{error}</span> : n === 0 ? 'Log lines are kept for ever.' : `Log lines are purged ${n} days after a run finishes.`}
      </p>
      <Diagnostics error={save.error} />
      {canEdit && (
        <button type="submit" className="primary" disabled={save.busy || Boolean(error)}>
          {save.busy && <Dots />}
          Save log retention
        </button>
      )}
    </form>
  );
}

// ArtifactRetentionForm sets how long a finished run's artifacts are kept (0 keeps them for ever)
// and how many newest successful runs of each pipeline keep their artifacts whatever the window.
// These are admin settings with a built-in default (30 days, 10 runs); there is no env var.
function ArtifactRetentionForm({ days, keepRuns, canEdit, onSaved }) {
  const [daysText, setDaysText] = useState(String(days));
  const [keepText, setKeepText] = useState(String(keepRuns));
  const save = useAction();
  const toast = useToast();
  const d = Number(daysText.trim());
  const k = Number(keepText.trim());
  const daysError = daysText.trim() === '' || !Number.isInteger(d) || d < 0 || d > 3650 ? 'Enter a whole number of days from 0 to 3650. 0 keeps artifacts for ever.' : null;
  const keepError = keepText.trim() === '' || !Number.isInteger(k) || k < 0 || k > 100000 ? 'Enter a whole number from 0 to 100000.' : null;
  const error = daysError || keepError;
  const submit = async (e) => {
    e.preventDefault();
    if (error || !(await save.run(() => api('/api/retention/artifacts', { method: 'PUT', body: { artifactRetentionDays: d, artifactKeepRuns: k } })))) return;
    toast(d === 0 ? 'Artifacts are now kept for ever' : `Artifacts are pruned after ${d} days`);
    onSaved();
  };
  return (
    <form onSubmit={submit} noValidate>
      <p className="mb-3.5 max-w-[64ch] text-ink-2">
        The artifacts of a finished run are pruned this many days after it finishes. 0 keeps them for ever. The newest successful runs of each pipeline keep their artifacts whatever the window.
      </p>
      <div className="max-w-[64ch]">
        <Field label="Prune artifacts after" hint="days">
          <input type="text" inputMode="numeric" disabled={!canEdit} value={daysText} onChange={(e) => setDaysText(e.target.value)} />
        </Field>
        {daysError && daysText.trim() !== '' && <p className="mb-1 text-bad">{daysError}</p>}
        <Field label="Newest successful runs that keep artifacts" hint="per pipeline">
          <input type="text" inputMode="numeric" disabled={!canEdit} value={keepText} onChange={(e) => setKeepText(e.target.value)} />
        </Field>
      </div>
      <p className="mb-1 max-w-[64ch]" role="status">
        {error ? <span className="text-bad">{error}</span> : d === 0 ? `Artifacts are kept for ever; the ${k} newest successful runs per pipeline keep theirs.` : `Artifacts are pruned ${d} days after a run finishes; the ${k} newest successful runs per pipeline keep theirs.`}
      </p>
      <Diagnostics error={save.error} />
      {canEdit && (
        <button type="submit" className="primary" disabled={save.busy || Boolean(error)}>
          {save.busy && <Dots />}
          Save artifact retention
        </button>
      )}
    </form>
  );
}

// PolicyPanel is the form of the policy at base (GET and PUT base, POST base/preview). canEdit
// shows Save; clearable adds Remove override for a level that can inherit everything. canPreview
// shows Preview deletions: the default policy's preview needs retentiondefaults.edit, a project's
// only retention.view.
export function PolicyPanel({ title, base, canEdit, canPreview = true, clearable, prodReleases, intro, onSaved }) {
  const poll = usePoll(() => api(base), null, [base]);
  return (
    <Panel title={title} poll={poll}>
      {(d) => (
        <PolicyForm
          key={JSON.stringify(d.policy)}
          base={base}
          d={d}
          canEdit={canEdit}
          canPreview={canPreview}
          clearable={clearable}
          prodReleases={prodReleases}
          intro={intro}
          reload={() => (poll.reload(), onSaved?.())}
        />
      )}
    </Panel>
  );
}

function PolicyForm({ base, d, canEdit, canPreview, clearable, prodReleases, intro, reload }) {
  const [form, setForm] = useState(toForm(d.policy));
  const [prod, setProd] = useState(d.policy.keepProdReleases == null ? '' : String(d.policy.keepProdReleases));
  const [preview, setPreview] = useState(null);
  const save = useAction();
  const dry = useAction();
  const toast = useToast();
  const parsed = toBody(form);
  const parsedProd = prodReleases ? parseProd(prod) : { value: undefined };
  const error = parsed.error || parsedProd.error;
  const set = (key) => (e) => {
    setForm({ ...form, [key]: e.target.value });
    setPreview(null);
  };
  // the policy body: the four shared fields, plus keepProdReleases on the levels that carry it.
  const body = () => (error ? null : prodReleases ? { ...parsed.body, keepProdReleases: parsedProd.value } : parsed.body);
  // what applies if the form were saved: its own fields over what the level inherits
  const applied = Object.fromEntries(FIELDS.map((f) => [f.key, parsed.body?.[f.key] ?? d.inherited[f.key]]));

  const submit = async (e, b = body(), name = 'save') => {
    e.preventDefault();
    if (!b || !(await save.run(() => api(base, { method: 'PUT', body: b }), name))) return;
    toast(clearable && Object.values(b).every((v) => v === null) ? 'Override removed' : 'Retention policy saved');
    reload();
  };
  const run = async () => {
    const res = await dry.run(() => api(`${base}/preview`, { method: 'POST', body: { policy: body() } }));
    if (res) setPreview(res.value);
  };

  return (
    <form onSubmit={submit} noValidate>
      {intro && <p className="mb-3.5 max-w-[64ch] text-ink-2">{intro}</p>}
      <div className="grid gap-x-6 sm:grid-cols-2 lg:grid-cols-3">
        {FIELDS.map((f) => (
          <Field key={f.key} label={f.label} hint={f.unit}>
            <input
              type="text"
              inputMode="numeric"
              disabled={!canEdit}
              value={form[f.key]}
              placeholder={inheritWord(d.inherited[f.key])}
              onChange={set(f.key)}
            />
          </Field>
        ))}
        {prodReleases && (
          <Field label="Production environments keep" hint="newest passing releases per production environment">
            <input
              type="text"
              inputMode="numeric"
              disabled={!canEdit}
              value={prod}
              placeholder={`Inherits ${d.inherited.keepProdReleases ?? 1}`}
              onChange={(e) => (setProd(e.target.value), setPreview(null))}
            />
          </Field>
        )}
      </div>
      <p className="mb-1 max-w-[64ch]" role="status">
        {error ? <span className="text-bad">{error}</span> : describe(applied)}
      </p>
      <p className="mb-3.5 max-w-[64ch] text-sm text-ink-2">{KEPT}</p>
      <Diagnostics error={save.error || dry.error} />
      <div className="flex flex-wrap gap-2">
        {canEdit && (
          <button type="submit" className="primary" disabled={save.busy || Boolean(error)}>
            {save.busy === 'save' && <Dots />}
            Save policy
          </button>
        )}
        {canPreview && (
          <button type="button" disabled={dry.busy || Boolean(error)} onClick={run}>
            {dry.busy && <Dots />}
            Preview deletions
          </button>
        )}
        {canEdit && clearable && Object.values(d.policy).some((v) => v != null) && (
          <button type="button" className="text" disabled={save.busy} onClick={(e) => submit(e, {}, 'clear')}>
            {save.busy === 'clear' && <Dots />}
            Remove override
          </button>
        )}
      </div>
      {preview && <Preview p={preview} />}
    </form>
  );
}

// Preview is the dry run: how many runs the policy deletes now and the oldest of them.
function Preview({ p }) {
  return (
    <section className="mt-6" aria-label="Dry run">
      <p className="mb-2 font-semibold" role="status">
        {previewSentence(p)}
      </p>
      {p.items.length > 0 && (
        <>
          <Table label="Runs the policy deletes" head={['Pipeline', 'Run', 'Result', 'Finished', { label: 'Artifacts', num: true }]}>
            {p.items.map((r) => (
              <tr key={r.id}>
                <td>{r.pipeline}</td>
                <td>
                  <a className="font-bold no-underline hover:underline" href={`/runs/${r.id}`}>
                    {r.buildNumber || `#${r.number}`}
                  </a>
                </td>
                <td>{r.result}</td>
                <td className="text-sm whitespace-nowrap text-ink-2">
                  <Time iso={r.finishedAt} />
                </td>
                <td className="num">{bytes(r.artifactBytes)}</td>
              </tr>
            ))}
          </Table>
          {p.count > p.items.length && <p className="mt-2 text-sm text-ink-2">Showing the oldest {p.items.length} of {p.count.toLocaleString('en-US')}.</p>}
        </>
      )}
    </section>
  );
}

// Usage is the project's storage: artifacts and cache are measured, logs are counted in lines
// and sized at an average line (the answer's logBytesIsEstimate).
function Usage({ project, d }) {
  const u = d.usage;
  const cell = 'flex flex-col gap-0.5';
  return (
    <>
      <dl className="mb-5 flex flex-wrap gap-x-10 gap-y-3">
        <div className={cell}>
          <dt className="text-sm text-ink-2">Artifacts</dt>
          <dd className="text-lg font-bold tabular-nums">{bytes(u.artifactBytes)}</dd>
        </div>
        <div className={cell}>
          <dt className="text-sm text-ink-2">Cache</dt>
          <dd className="text-lg font-bold tabular-nums">{bytes(u.cacheBytes)}</dd>
        </div>
        <div className={cell}>
          <dt className="text-sm text-ink-2">Logs, estimated</dt>
          <dd className="text-lg font-bold tabular-nums">{bytes(u.logBytesEstimate)}</dd>
        </div>
        <div className={cell}>
          <dt className="text-sm text-ink-2">Runs</dt>
          <dd className="text-lg font-bold tabular-nums">{u.runs.toLocaleString('en-US')}</dd>
        </div>
      </dl>
      <Table
        label="Storage by pipeline"
        head={['Pipeline', { label: 'Runs', num: true }, { label: 'Artifacts', num: true }, { label: 'Cache', num: true }, { label: 'Logs, estimated', num: true }]}
      >
        {d.pipelines.map((p) => (
          <tr key={p.id}>
            <td>
              <a className="font-bold no-underline hover:underline" href={projectPath(project, `/pipelines/${p.id}`)}>
                {p.name}
              </a>
            </td>
            <td className="num">{p.runs.toLocaleString('en-US')}</td>
            <td className="num">{bytes(p.artifactBytes)}</td>
            <td className="num">{bytes(p.cacheBytes)}</td>
            <td className="num">{bytes(p.logBytesEstimate)}</td>
          </tr>
        ))}
      </Table>
      <p className="mt-2 max-w-[64ch] text-sm text-ink-2">Log sizes are an estimate: the server counts stored lines and sizes each at 100 bytes.</p>
    </>
  );
}
