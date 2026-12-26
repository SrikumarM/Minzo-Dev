// SPDX-License-Identifier: Apache-2.0
//
// Database backups (ADR 0047, ADR 0049): Backups > Database backups, with three tabs. Backups >
// Audit log backups reuses the same screens for the incremental audit log jobs (kind audit), with
// tabs Jobs and Destinations; its runs are viewed with Load on the Audit log, never restored.
// Overview shows the database's size, its table sizes and each job's last and next backup;
// Destinations lists the S3 buckets and local folders (ADR 0050) backups go to, with Test; Jobs lists the scheduled jobs, each
// with Run now and its history, from which a backup can be restored. Design: the Tokens and Notifications pattern, nothing new: a page
// header with the create button, one table, forms in a md Dialog, row actions as icon buttons.
// The restore is the one loud moment: a danger dialog with the warning box, the key fingerprint the
// file must match, the database name typed to confirm, and the master key acknowledgement only when
// the server asks for it.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { bytes } from '../lib/run.js';
import { elapsed } from '../lib/time.js';
import { useAction, usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { CHECK, Field } from '../ui/Field.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { LinkTabs } from '../ui/Tabs.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';

const WARN_BOX = 'mb-4 max-w-[72ch] rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn';
const dash = <span className="text-ink-2">-</span>;
const TYPES = { s3: 'S3 bucket', local: 'Local folder' };

// KINDS are the two backup screens: their title and tabs. Destinations are shared by both.
const KINDS = {
  database: {
    title: 'Database backups',
    tabs: [
      { id: 'overview', label: 'Overview', href: '/backups/database' },
      { id: 'jobs', label: 'Jobs', href: '/backups/database/jobs' },
      { id: 'destinations', label: 'Destinations', href: '/backups/database/destinations' },
    ],
  },
  audit: {
    title: 'Audit log backups',
    tabs: [
      { id: 'jobs', label: 'Jobs', href: '/backups/audit-log' },
      { id: 'destinations', label: 'Destinations', href: '/backups/audit-log/destinations' },
    ],
  },
};
const kindOf = (j) => j.kind ?? 'database';

export const AuditBackupDestinations = (props) => <BackupDestinations {...props} kind="audit" />;
export const AuditBackupJobs = (props) => <BackupJobs {...props} kind="audit" />;

export function BackupDestinations({ session, kind = 'database' }) {
  const list = usePoll(() => api('/api/backups/destinations'), 30000);
  const [editing, setEditing] = useState(null); // {} for a new one
  const [deleting, setDeleting] = useState(null);
  const toast = useToast();
  const manage = session.can('backups.manage');
  const test = async (d) => {
    try {
      const r = await api(`/api/backups/destinations/${d.id}/test`, { method: 'POST' });
      toast(r.ok ? `${d.name} is reachable: a test object was written and deleted` : `${d.name} failed the test: ${r.error}`);
    } catch (e) {
      toast(e.message);
    }
  };
  const create = manage && (
    <button type="button" className="primary" onClick={() => setEditing({})}>
      Add destination
    </button>
  );
  return (
    <>
      <PageHeader
        title={KINDS[kind].title}
        description="S3 buckets or server folders that database and audit log backups go to. Buckets use the artifact store's credentials, so none are entered here."
        actions={create}
      />
      <BackupTabs kind={kind} current="destinations" />
      <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="No destinations. Add a bucket or folder for backups first, then a backup job.">
        {(d) => (
          <Table label="Backup destinations" head={['Name', 'Type', 'Location', 'Prefix', 'Region', 'Endpoint', { label: 'Jobs', num: true }, ...(manage ? [''] : [])]}>
            {d.items.map((x) => (
              <tr key={x.id}>
                <td className="font-semibold">{x.name}</td>
                <td>{TYPES[x.type]}</td>
                <td className="[overflow-wrap:anywhere]">{x.type === 'local' ? x.path : x.bucket}</td>
                <td>{x.prefix || dash}</td>
                <td>{x.type === 'local' ? dash : x.region || <span className="text-ink-2">Default</span>}</td>
                <td className="[overflow-wrap:anywhere]">{x.type === 'local' ? dash : x.endpoint || <span className="text-ink-2">Default</span>}</td>
                <td className="num">{x.jobs}</td>
                {manage && (
                  <td className="w-px text-right">
                    <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                      <IconButton icon="resync" label={`Test ${x.name}`} onClick={() => test(x)} />
                      <IconButton icon="rename" label={`Edit ${x.name}`} onClick={() => setEditing(x)} />
                      <IconButton icon="trash" label={`Delete ${x.name}`} danger onClick={() => setDeleting(x)} />
                    </span>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {editing && (
        <DestinationForm
          dest={editing}
          onClose={(saved) => {
            setEditing(null);
            if (saved) {
              toast(editing.id ? 'Destination saved' : 'Destination added');
              list.reload();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete destination ${deleting.name}?`}
          label="Delete destination"
          path={`/api/backups/destinations/${deleting.id}`}
          method="DELETE"
          text="The backups already in its bucket or folder stay there."
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Destination deleted');
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

function DestinationForm({ dest, onClose }) {
  const [form, setForm] = useState({ name: '', type: 's3', path: '', bucket: '', prefix: '', region: '', endpoint: '', ...dest });
  const local = form.type === 'local';
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  const submit = async () => {
    const { name, type, path, bucket, prefix, region, endpoint } = form;
    const body = local ? { name, type, path } : { name, type, bucket, prefix, region, endpoint };
    const call = dest.id ? api(`/api/backups/destinations/${dest.id}`, { method: 'PUT', body }) : api('/api/backups/destinations', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={dest.id ? `Edit ${dest.name}` : 'Add destination'} onClose={() => onClose(false)} onSubmit={submit} submitLabel={dest.id ? 'Save destination' : 'Add destination'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Type">
        <select value={form.type} onChange={set('type')}>
          {Object.entries(TYPES).map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
      </Field>
      {local ? (
        <>
          <p className={WARN_BOX}>A local backup sits on the same host as the database, so it does not survive losing that host. Copy the folder to another place.</p>
          <Field label="Folder" hint="A folder under the server's MZ_BACKUP_DIR, such as prod or minzo/prod.">
            <input required maxLength={200} spellCheck={false} value={form.path} onChange={set('path')} />
          </Field>
        </>
      ) : (
        <>
      <Field label="Bucket" hint="Not the artifact bucket: backups need a bucket of their own.">
        <input required spellCheck={false} value={form.bucket} onChange={set('bucket')} />
      </Field>
      <Field label="Prefix" hint="Optional folder for the backups in the bucket, such as minzo/prod.">
        <input spellCheck={false} value={form.prefix} onChange={set('prefix')} />
      </Field>
      <Field label="Region" hint="Optional. Empty uses the artifact store's region.">
        <input spellCheck={false} value={form.region} onChange={set('region')} />
      </Field>
      <Field label="Endpoint" hint="Optional. Empty uses the artifact store's endpoint.">
        <input type="url" spellCheck={false} value={form.endpoint} onChange={set('endpoint')} />
      </Field>
        </>
      )}
    </Dialog>
  );
}

const STATUS = { queued: ['queued', 'Queued'], running: ['running', 'Running'], succeeded: ['succeeded', 'Succeeded'], failed: ['failed', 'Failed'] };
const RunChip = ({ run }) => (run ? <Chip lamp={STATUS[run.status][0]}>{STATUS[run.status][1]}</Chip> : <span className="text-ink-2">Never run</span>);

// BackupTabs are the tabs of a backup screen; each is its own address, so the old
// /organization/backups/jobs and /organization/backups/destinations links redirect to their tab.
function BackupTabs({ kind = 'database', current }) {
  return <LinkTabs label={KINDS[kind].title} tabs={KINDS[kind].tabs} value={current} />;
}

const FACT = 'grid gap-0.5';
const FACT_LABEL = 'text-xs font-semibold text-ink-2';
const total = (rows, k) => rows.reduce((n, t) => n + t[k], 0);

// BackupOverview is the Overview tab (ADR 0049): what is being backed up and how it is going. The
// table sizes carry the one visual: a bar per table, its share of all the tables.
export function BackupOverview() {
  const db = usePoll(() => api('/api/backups/database'), 60000);
  const jobs = usePoll(() => api('/api/backups/jobs'), 30000);
  return (
    <>
      <PageHeader title="Database backups" description="How large the database is, which tables make it large, and how its backups are doing." />
      <BackupTabs kind="database" current="overview" />
      <div className="grid gap-9">
        <Panel poll={db}>
          {(d) => {
            const sum = total(d.tables, 'totalBytes');
            return (
              <>
                <dl className="mb-6 flex flex-wrap gap-x-10 gap-y-3">
                  <div className={FACT}>
                    <dt className={FACT_LABEL}>Database</dt>
                    <dd className="font-semibold">{d.database}</dd>
                  </div>
                  <div className={FACT}>
                    <dt className={FACT_LABEL}>Size</dt>
                    <dd className="text-2xl font-bold tabular-nums">{bytes(d.totalBytes)}</dd>
                  </div>
                  <div className={FACT}>
                    <dt className={FACT_LABEL}>PostgreSQL</dt>
                    <dd className="font-semibold">{d.postgresVersion}</dd>
                  </div>
                </dl>
                <Table
                  label="Table sizes"
                  scroll
                  head={['Table', { label: 'Total', num: true }, { label: 'Data', num: true }, { label: 'Indexes', num: true }, { label: 'Rows (estimate)', num: true }]}
                >
                  {d.tables.map((t) => (
                    <tr key={t.name}>
                      <td className="min-w-[24ch]">
                        <code>{t.name}</code>
                        <span className="mt-1 block h-1 rounded-full bg-tint" aria-hidden="true">
                          <span className="block h-1 rounded-full bg-brand" style={{ width: `${sum ? Math.max((t.totalBytes / sum) * 100, 0.5) : 0}%` }} />
                        </span>
                      </td>
                      <td className="num font-semibold">{bytes(t.totalBytes)}</td>
                      <td className="num">{bytes(t.tableBytes)}</td>
                      <td className="num">{bytes(t.indexBytes)}</td>
                      <td className="num">{t.estimatedRows.toLocaleString()}</td>
                    </tr>
                  ))}
                  <tr className="border-t border-edge">
                    <td className="font-semibold">All {d.tables.length} tables</td>
                    <td className="num font-bold">{bytes(sum)}</td>
                    <td className="num">{bytes(total(d.tables, 'tableBytes'))}</td>
                    <td className="num">{bytes(total(d.tables, 'indexBytes'))}</td>
                    <td className="num">{total(d.tables, 'estimatedRows').toLocaleString()}</td>
                  </tr>
                </Table>
              </>
            );
          }}
        </Panel>
        <Panel
          title="Backup jobs"
          poll={jobs}
          empty={(d) => !d.items.some((j) => kindOf(j) === 'database')}
          emptyText="No backup jobs yet. Add a destination, then a job, to back the database up on a schedule."
          emptyAction={<a href="/backups/database/jobs">Open Jobs</a>}
        >
          {(d) => (
            <Table label="Last and next backups" head={['Job', 'Last backup', { label: 'Size', num: true }, 'Next run']}>
              {d.items.filter((j) => kindOf(j) === 'database').map((j) => (
                <tr key={j.id}>
                  <td className="font-semibold">{j.name}</td>
                  <td className="text-sm whitespace-nowrap">
                    <RunChip run={j.lastRun} /> {j.lastRun && <Time iso={j.lastRun.finishedAt ?? j.lastRun.queuedAt} />}
                  </td>
                  <td className="num">{j.lastRun?.sizeBytes != null ? bytes(j.lastRun.sizeBytes) : dash}</td>
                  <td className="text-sm">{j.nextRun ? <Time iso={j.nextRun} /> : <span className="text-ink-2">{j.enabled ? 'Not within a year' : 'Disabled'}</span>}</td>
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      </div>
    </>
  );
}

export default function BackupJobs({ session, kind = 'database' }) {
  const audit = kind === 'audit';
  const jobs = usePoll(() => api('/api/backups/jobs'), 10000);
  const dests = usePoll(() => api('/api/backups/destinations'), 60000);
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [history, setHistory] = useState(null);
  const [restoring, setRestoring] = useState(null);
  const toast = useToast();
  const manage = session.can('backups.manage');
  const run = async (j) => {
    try {
      await api(`/api/backups/jobs/${j.id}/run`, { method: 'POST' });
      toast(`${audit ? 'Audit log backup' : 'Backup'} of ${j.name} queued`);
      jobs.reload();
    } catch (e) {
      toast(e.message);
    }
  };
  const create = manage && (
    <button type="button" className="primary" onClick={() => setEditing({})} disabled={!dests.data?.items.length}>
      Add backup job
    </button>
  );
  const shown = jobs.data?.items.find((j) => j.id === history);
  const mine = (d) => d.items.filter((j) => kindOf(j) === kind);
  return (
    <>
      <PageHeader
        title={KINDS[kind].title}
        description={
          audit
            ? "Scheduled, encrypted copies of the audit log. Each run saves only the entries added since the last one, in a new file named with its time and range. Open a file with Load on the Audit log."
            : "Scheduled, encrypted backups of the database. Each is encrypted to the job's public key; restoring needs the private key, which the server never keeps."
        }
        actions={create}
      />
      <BackupTabs kind={kind} current="jobs" />
      <Panel
        poll={jobs}
        empty={(d) => mine(d).length === 0}
        emptyText={
          dests.data?.items.length === 0
            ? 'No backup jobs. Add a backup destination first.'
            : audit
              ? 'No audit log backup jobs. Add one to copy the audit log out of the database on a schedule.'
              : 'No backup jobs. Add one to back up the database on a schedule.'
        }
      >
        {(d) => (
          <Table label="Backup jobs" head={['Name', 'Destination', 'Schedule (UTC)', ...(audit ? [] : [{ label: 'Keep', num: true }]), 'State', 'Last backup', '']}>
            {mine(d).map((j) => (
              <tr key={j.id}>
                <td>
                  <button type="button" className="text no-underline hover:underline" onClick={() => setHistory(j.id)}>
                    {j.name}
                  </button>
                </td>
                <td>{j.destination}</td>
                <td>
                  <code>{j.cron}</code>
                </td>
                {!audit && <td className="num">{j.keepLast}</td>}
                <td>{j.enabled ? <Chip lamp="idle">Enabled</Chip> : <Chip lamp="disabled">Disabled</Chip>}</td>
                <td className="text-sm whitespace-nowrap">
                  <RunChip run={j.lastRun} /> {j.lastRun && <Time iso={j.lastRun.queuedAt} />}
                </td>
                <td className="w-px text-right">
                  <span className="inline-flex items-center gap-0.5 whitespace-nowrap">
                    <IconButton icon="history" label={`History of ${j.name}`} onClick={() => setHistory(j.id)} />
                    {manage && (
                      <>
                        <IconButton icon="play" label={`Run ${j.name} now`} onClick={() => run(j)} />
                        <IconButton icon="rename" label={`Edit ${j.name}`} onClick={() => setEditing(j)} />
                        <IconButton icon="trash" label={`Delete ${j.name}`} danger onClick={() => setDeleting(j)} />
                      </>
                    )}
                  </span>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {editing && (
        <JobForm
          job={editing}
          kind={kind}
          destinations={dests.data?.items ?? []}
          onClose={(saved) => {
            setEditing(null);
            if (saved) {
              toast(editing.id ? 'Backup job saved' : 'Backup job added');
              jobs.reload();
            }
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete backup job ${deleting.name}?`}
          label="Delete backup job"
          path={`/api/backups/jobs/${deleting.id}`}
          method="DELETE"
          text="Its history goes; the backups already in its destination stay there."
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Backup job deleted');
              jobs.reload();
            }
          }}
        />
      )}
      {shown && !restoring && <History job={shown} audit={audit} session={session} onRun={() => run(shown)} onRestore={setRestoring} onClose={() => setHistory(null)} />}
      {/* a sibling, not inside History: a dialog's form cannot hold another's */}
      {shown && restoring && <Restore run={restoring} job={shown} database={jobs.data.database} onClose={() => setRestoring(null)} />}
    </>
  );
}

function JobForm({ job, kind, destinations, onClose }) {
  const audit = kind === 'audit';
  const [form, setForm] = useState({
    name: job.name ?? '',
    destinationId: String(job.destinationId ?? destinations[0]?.id ?? ''),
    cron: job.cron ?? '0 2 * * *',
    keepLast: String(job.keepLast ?? 7),
    enabled: job.enabled ?? true,
    publicKey: job.publicKey ?? '',
  });
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  const submit = async () => {
    const body = { ...form, kind, destinationId: Number(form.destinationId), keepLast: Number(form.keepLast) };
    const call = job.id ? api(`/api/backups/jobs/${job.id}`, { method: 'PUT', body }) : api('/api/backups/jobs', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={job.id ? `Edit ${job.name}` : audit ? 'Add audit log backup job' : 'Add backup job'} onClose={() => onClose(false)} onSubmit={submit} submitLabel={job.id ? 'Save backup job' : 'Add backup job'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Destination">
        <select value={form.destinationId} onChange={set('destinationId')}>
          {destinations.map((d) => (
            <option key={d.id} value={d.id}>
              {d.name} ({d.type === 'local' ? d.path : d.bucket})
            </option>
          ))}
        </select>
      </Field>
      <Field label="Schedule" hint="Five-field cron, read in UTC. 0 2 * * * is every day at 02:00 UTC.">
        <input required spellCheck={false} value={form.cron} onChange={set('cron')} />
      </Field>
      {audit ? (
        <p className="mb-4 max-w-[72ch] text-sm text-ink-2">Every file is kept: each holds only the entries added since the one before, so deleting one would leave a gap.</p>
      ) : (
        <Field label="Keep the newest backups" hint="Older successful backups of this job are deleted from its destination after each new one.">
          <input type="number" min={1} max={1000} required value={form.keepLast} onChange={set('keepLast')} />
        </Field>
      )}
      <label className={CHECK}>
        <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} />
        Run on the schedule
      </label>
      <Field label="Public key" hint={audit ? 'The line minzo-server backup keygen printed. Keep its private key offline: it is the only way to open the files.' : 'The line minzo-server backup keygen printed. Keep its private key offline: it is the only way to restore.'}>
        <textarea required rows={2} spellCheck={false} value={form.publicKey} onChange={set('publicKey')} />
      </Field>
    </Dialog>
  );
}

function History({ job, audit, session, onRun, onRestore, onClose }) {
  const runs = usePoll(() => api(`/api/backups/jobs/${job.id}/runs`), 5000, [job.id]);
  const restore = !audit && session.can('backups.restore') && session.holdsAdmin(); // the server's 403 escalation otherwise
  return (
    <Dialog title={`${job.name} history`} size="lg" onClose={onClose}>
      <p className="mb-3 text-sm text-ink-2">
        Encrypted to key <code>{job.keyFingerprint}</code>. Destination {job.destination}.
      </p>
      {session.can('backups.manage') && (
        <button type="button" className="mb-4" onClick={onRun}>
          Run now
        </button>
      )}
      <Panel poll={runs} empty={(d) => d.items.length === 0} emptyText="No backups yet.">
        {(d) => (
          <Table label="Backup history" head={['Started', 'Duration', { label: 'Size', num: true }, ...(audit ? ['Entries'] : []), 'Object key', 'Status', ...(restore ? [''] : [])]}>
            {d.items.map((r) => (
              <tr key={r.id}>
                <td className="text-sm whitespace-nowrap">
                  <Time iso={r.startedAt ?? r.queuedAt} />
                </td>
                <td className="text-sm whitespace-nowrap">{r.startedAt ? elapsed(r.startedAt, r.finishedAt) : dash}</td>
                <td className="num">{r.sizeBytes != null && r.objectKey ? bytes(r.sizeBytes) : dash}</td>
                {audit && <td className="text-sm whitespace-nowrap">{r.auditFromSeq != null ? `${r.auditFromSeq.toLocaleString()} to ${r.auditToSeq.toLocaleString()}` : dash}</td>}
                <td className="text-sm [overflow-wrap:anywhere]">
                  {r.objectKey ?? (r.error ? <span className="text-bad">{r.error}</span> : audit && r.status === 'succeeded' ? <span className="text-ink-2">No new entries</span> : dash)}
                </td>
                <td>
                  <RunChip run={r} />
                  {r.trigger === 'safety' && <span className="ml-1.5 text-sm text-ink-2">Safety</span>}
                </td>
                {restore && (
                  <td className="w-px text-right">
                    {r.status === 'succeeded' && (
                      <button type="button" onClick={() => onRestore(r)}>
                        Restore
                      </button>
                    )}
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
    </Dialog>
  );
}

function Restore({ run, job, database, onClose }) {
  const [typed, setTyped] = useState('');
  const [key, setKey] = useState('');
  const [ack, setAck] = useState(false);
  const [askAck, setAskAck] = useState(false);
  const [started, setStarted] = useState(false);
  const act = useAction();
  const pick = async (e) => setKey(e.target.files[0] ? await e.target.files[0].text() : '');
  const submit = async () => {
    const res = await act.run(() =>
      api(`/api/backups/runs/${run.id}/restore`, { method: 'POST', body: { confirm: typed, privateKey: key, acknowledgeMasterKey: ack } }).catch((e) => {
        if (e.code === 'master_key_mismatch') setAskAck(true);
        throw e;
      }),
    );
    if (res) setStarted(true);
  };
  if (started) {
    return (
      <Dialog size="sm" title="Restoring" onClose={onClose}>
        <p>The server is taking a safety backup, then restoring. It answers nothing until it restarts; reload the page in a few minutes.</p>
      </Dialog>
    );
  }
  return (
    <Dialog title="Restore this backup?" onClose={onClose} onSubmit={submit} submitLabel="Restore database" busy={act.busy} submitDisabled={typed !== database || !key || (askAck && !ack)} error={act.error} danger>
      <p className={WARN_BOX}>
        Every table of the database is replaced with this backup. Work since <Time iso={run.startedAt} /> is lost, and everyone is signed out. The server takes a safety backup to {job.destination} first, then restarts. Artifacts and caches are not part of the backup.
      </p>
      <Field label="Private key file" hint={`The key file whose public key has fingerprint ${job.keyFingerprint}. It is used for this restore only and not stored.`}>
        <input type="file" onChange={pick} />
      </Field>
      {askAck && (
        <label className={CHECK}>
          <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
          Restore anyway: secrets made under another master key will not decrypt
        </label>
      )}
      <Field label={`Type ${database} to confirm`}>
        <input autoComplete="off" spellCheck={false} value={typed} onChange={(e) => setTyped(e.target.value)} />
      </Field>
    </Dialog>
  );
}
