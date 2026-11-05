// SPDX-License-Identifier: Apache-2.0
//
// Database backups (ADR 0047): Administration > Backup destinations lists the S3 buckets backups go
// to, with Test, and Backup jobs lists the scheduled jobs, each with Run now and its history, from
// which a backup can be restored. Design: the Robots and Notifications pattern, nothing new: a page
// header with the create button, one table, forms in a md Dialog, row actions in an overflow menu.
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
import { OverflowMenu } from '../ui/OverflowMenu.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';

const WARN_BOX = 'mb-4 max-w-[72ch] rounded-ctl bg-warn-tint px-3.5 py-[11px] text-warn';
const dash = <span className="text-ink-2">-</span>;

export function BackupDestinations({ session }) {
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
        title="Backup destinations"
        description="S3 buckets that database backups go to. They use the artifact store's credentials, so none are entered here."
        actions={create}
      />
      <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="No destinations. Add a bucket for backups first, then a backup job." emptyAction={create}>
        {(d) => (
          <Table label="Backup destinations" head={['Name', 'Bucket', 'Prefix', 'Region', 'Endpoint', { label: 'Jobs', num: true }, ...(manage ? [''] : [])]}>
            {d.items.map((x) => (
              <tr key={x.id}>
                <td className="font-semibold">{x.name}</td>
                <td>{x.bucket}</td>
                <td>{x.prefix || dash}</td>
                <td>{x.region || <span className="text-ink-2">Default</span>}</td>
                <td className="[overflow-wrap:anywhere]">{x.endpoint || <span className="text-ink-2">Default</span>}</td>
                <td className="num">{x.jobs}</td>
                {manage && (
                  <td className="w-px text-right">
                    <OverflowMenu
                      label={`More actions for ${x.name}`}
                      items={[
                        { label: 'Test', onSelect: () => test(x) },
                        { label: 'Edit', onSelect: () => setEditing(x) },
                        { label: 'Delete', danger: true, onSelect: () => setDeleting(x) },
                      ]}
                    />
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
          text="The backups already in the bucket stay there."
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
  const [form, setForm] = useState({ name: '', bucket: '', prefix: '', region: '', endpoint: '', ...dest });
  const act = useAction();
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  const submit = async () => {
    const { name, bucket, prefix, region, endpoint } = form;
    const body = { name, bucket, prefix, region, endpoint };
    const call = dest.id ? api(`/api/backups/destinations/${dest.id}`, { method: 'PUT', body }) : api('/api/backups/destinations', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={dest.id ? `Edit ${dest.name}` : 'Add destination'} onClose={() => onClose(false)} onSubmit={submit} submitLabel={dest.id ? 'Save destination' : 'Add destination'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Bucket" hint="Not the artifact bucket: backups need a bucket of their own.">
        <input required spellCheck={false} value={form.bucket} onChange={set('bucket')} />
      </Field>
      <Field label="Prefix" hint="Optional folder for the backups in the bucket, such as agenthall/prod.">
        <input spellCheck={false} value={form.prefix} onChange={set('prefix')} />
      </Field>
      <Field label="Region" hint="Optional. Empty uses the artifact store's region.">
        <input spellCheck={false} value={form.region} onChange={set('region')} />
      </Field>
      <Field label="Endpoint" hint="Optional. Empty uses the artifact store's endpoint.">
        <input type="url" spellCheck={false} value={form.endpoint} onChange={set('endpoint')} />
      </Field>
    </Dialog>
  );
}

const STATUS = { queued: ['queued', 'Queued'], running: ['running', 'Running'], succeeded: ['succeeded', 'Succeeded'], failed: ['failed', 'Failed'] };
const RunChip = ({ run }) => (run ? <Chip lamp={STATUS[run.status][0]}>{STATUS[run.status][1]}</Chip> : <span className="text-ink-2">Never run</span>);

export default function BackupJobs({ session }) {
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
      toast(`Backup of ${j.name} queued`);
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
  return (
    <>
      <PageHeader
        title="Backup jobs"
        description="Scheduled, encrypted backups of the database. Each is encrypted to the job's public key; restoring needs the private key, which the server never keeps."
        actions={create}
      />
      <Panel
        poll={jobs}
        empty={(d) => d.items.length === 0}
        emptyText={dests.data?.items.length === 0 ? 'No backup jobs. Add a backup destination first.' : 'No backup jobs. Add one to back up the database on a schedule.'}
        emptyAction={create}
      >
        {(d) => (
          <Table label="Backup jobs" head={['Name', 'Destination', 'Schedule (UTC)', { label: 'Keep', num: true }, 'State', 'Last backup', '']}>
            {d.items.map((j) => (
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
                <td className="num">{j.keepLast}</td>
                <td>{j.enabled ? <Chip lamp="idle">Enabled</Chip> : <Chip lamp="disabled">Disabled</Chip>}</td>
                <td className="text-sm whitespace-nowrap">
                  <RunChip run={j.lastRun} /> {j.lastRun && <Time iso={j.lastRun.queuedAt} />}
                </td>
                <td className="w-px text-right">
                  <OverflowMenu
                    label={`More actions for ${j.name}`}
                    items={[
                      { label: 'History', onSelect: () => setHistory(j.id) },
                      manage && { label: 'Run now', onSelect: () => run(j) },
                      manage && { label: 'Edit', onSelect: () => setEditing(j) },
                      manage && { label: 'Delete', danger: true, onSelect: () => setDeleting(j) },
                    ].filter(Boolean)}
                  />
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {editing && (
        <JobForm
          job={editing}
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
          text="Its history goes; the backups already in the bucket stay there."
          onClose={(done) => {
            setDeleting(null);
            if (done) {
              toast('Backup job deleted');
              jobs.reload();
            }
          }}
        />
      )}
      {shown && !restoring && <History job={shown} session={session} onRun={() => run(shown)} onRestore={setRestoring} onClose={() => setHistory(null)} />}
      {/* a sibling, not inside History: a dialog's form cannot hold another's */}
      {shown && restoring && <Restore run={restoring} job={shown} database={jobs.data.database} onClose={() => setRestoring(null)} />}
    </>
  );
}

function JobForm({ job, destinations, onClose }) {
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
    const body = { ...form, destinationId: Number(form.destinationId), keepLast: Number(form.keepLast) };
    const call = job.id ? api(`/api/backups/jobs/${job.id}`, { method: 'PUT', body }) : api('/api/backups/jobs', { method: 'POST', body });
    if (await act.run(() => call)) onClose(true);
  };
  return (
    <Dialog title={job.id ? `Edit ${job.name}` : 'Add backup job'} onClose={() => onClose(false)} onSubmit={submit} submitLabel={job.id ? 'Save backup job' : 'Add backup job'} busy={act.busy} error={act.error}>
      <Field label="Name">
        <input required maxLength={100} value={form.name} onChange={set('name')} />
      </Field>
      <Field label="Destination">
        <select value={form.destinationId} onChange={set('destinationId')}>
          {destinations.map((d) => (
            <option key={d.id} value={d.id}>
              {d.name} ({d.bucket})
            </option>
          ))}
        </select>
      </Field>
      <Field label="Schedule" hint="Five-field cron, read in UTC. 0 2 * * * is every day at 02:00 UTC.">
        <input required spellCheck={false} value={form.cron} onChange={set('cron')} />
      </Field>
      <Field label="Keep the newest backups" hint="Older successful backups of this job are deleted from the bucket after each new one.">
        <input type="number" min={1} max={1000} required value={form.keepLast} onChange={set('keepLast')} />
      </Field>
      <label className={CHECK}>
        <input type="checkbox" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} />
        Run on the schedule
      </label>
      <Field label="Public key" hint="The line agenthall-server backup keygen printed. Keep its private key offline: it is the only way to restore.">
        <textarea required rows={2} spellCheck={false} value={form.publicKey} onChange={set('publicKey')} />
      </Field>
    </Dialog>
  );
}

function History({ job, session, onRun, onRestore, onClose }) {
  const runs = usePoll(() => api(`/api/backups/jobs/${job.id}/runs`), 5000, [job.id]);
  const restore = session.can('backups.restore');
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
          <Table label="Backup history" head={['Started', 'Duration', { label: 'Size', num: true }, 'Object key', 'Status', ...(restore ? [''] : [])]}>
            {d.items.map((r) => (
              <tr key={r.id}>
                <td className="text-sm whitespace-nowrap">
                  <Time iso={r.startedAt ?? r.queuedAt} />
                </td>
                <td className="text-sm whitespace-nowrap">{r.startedAt ? elapsed(r.startedAt, r.finishedAt) : dash}</td>
                <td className="num">{r.sizeBytes != null ? bytes(r.sizeBytes) : dash}</td>
                <td className="text-sm [overflow-wrap:anywhere]">{r.objectKey ?? (r.error ? <span className="text-bad">{r.error}</span> : dash)}</td>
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
    const res = await act.run(() => api(`/api/backups/runs/${run.id}/restore`, { method: 'POST', body: { confirm: typed, privateKey: key, acknowledgeMasterKey: ack } }));
    if (res) setStarted(true);
    else setAskAck(true); // a master key mismatch (409) asks once; showing the box early does no harm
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
