// SPDX-License-Identifier: Apache-2.0
//
// Connections (docs/web-ui.md section 11): the project's connections, created and edited in a side
// sheet. auth and the webhook secret are write-only: the edit form shows "Set" with Replace and
// never a value.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { AUTH, GIT_KINDS, connectionBody } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { CopyButton } from '../ui/Copy.jsx';
import { SideSheet } from '../ui/Dialog.jsx';
import { Field } from '../ui/Field.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { everyPage } from '../lib/dashboard.js';
import './settings.css';

const KINDS = Object.keys(AUTH);
const METHODS = { token: 'Token', basic: 'Username and password', none: 'None, a public repository' };
const webhooked = (mode) => mode === 'webhook' || mode === 'both';
const dash = <span className="muted">-</span>;

export default function Connections({ project, session }) {
  const list = usePoll(() => everyPage('/api/connections'), 15000);
  const [editing, setEditing] = useState(null); // {} for a new connection
  const [search, setSearch] = useState('');
  const toast = useToast();
  const edit = session.can('connections.edit', project);
  const add = session.can('connections.create', project) && (
    <button type="button" className="primary" onClick={() => setEditing({})}>
      New connection
    </button>
  );
  const q = search.trim().toLowerCase();
  const mine = (d) => d.items.filter((c) => c.project === project);
  const shown = (d) => mine(d).filter((c) => c.name.toLowerCase().includes(q) || c.url.toLowerCase().includes(q));
  return (
    <>
      <PageHeader title="Connections" description={`The git hosts and registries pipelines in ${project} read from.`} actions={add} />
      <div className="sheet">
        <Panel
          poll={list}
          empty={(d) => mine(d).length === 0}
          emptyText={`No connections in ${project}. Create one so pipelines can read a git host or a registry.`}
          >
          {(d) => (
            <>
              <Toolbar searchLabel="Search connections" search={search} onSearch={setSearch} count={`${shown(d).length} of ${mine(d).length}`} />
              <Table label="Connections" head={['Name', 'Kind', 'Trigger mode', 'Webhook URL', 'Poll health', 'Status health', ...(edit ? [''] : [])]}>
                {shown(d).map((c) => (
                  <tr key={c.id}>
                    <td>
                      <span className="row-name">{c.name}</span>
                      <span className="subline">{c.url}</span>
                    </td>
                    <td>{c.kind}</td>
                    <td>{c.triggerMode ?? dash}</td>
                    <td className="wrap">
                      {webhooked(c.triggerMode) ? (
                        <span className="copy-cell">
                          {c.webhookUrl}
                          <CopyButton text={c.webhookUrl} label={`Copy webhook URL of ${c.name}`} />
                        </span>
                      ) : (
                        dash
                      )}
                    </td>
                    <td>
                      <PollHealth c={c} />
                    </td>
                    <td>
                      <StatusHealth c={c} />
                    </td>
                    {edit && (
                      <td className="actions-cell">
                        <button type="button" className="text" aria-label={`Edit ${c.name}`} onClick={() => setEditing(c)}>
                          Edit
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </Table>
              {shown(d).length === 0 && <p className="panel-state muted">No connection matches {search.trim()}.</p>}
            </>
          )}
        </Panel>
      </div>
      {editing && (
        <ConnectionForm
          conn={editing.id ? editing : null}
          project={project}
          onClose={(name) => {
            setEditing(null);
            if (name) {
              toast(editing.id ? `Connection ${name} saved` : `Connection ${name} created`);
              list.reload();
            }
          }}
        />
      )}
    </>
  );
}

function PollHealth({ c }) {
  const s = c.pollState;
  if (!s || c.triggerMode === 'webhook') return dash;
  if (s.lastError) return <Problem label="Poll failed" text={s.lastError} />;
  if (!s.lastPollAt) return <span className="muted">Not polled yet</span>;
  return (
    <span>
      Last poll <Time iso={s.lastPollAt} />
    </span>
  );
}

function StatusHealth({ c }) {
  const s = c.statusState;
  if (!s || !c.reportStatus) return dash;
  if (s.lastError) {
    const stopped = s.stopped ? ` ${s.stopped} ${s.stopped === 1 ? 'status' : 'statuses'} stopped.` : '';
    return <Problem label="Status post failed" text={s.lastError + stopped} />;
  }
  return <span>Delivering</span>;
}

function Problem({ label, text }) {
  return (
    <span className="problem">
      <span className="warn">{label}</span>
      <span className="wrap">{text}</span>
    </span>
  );
}

function ConnectionForm({ conn, project, onClose }) {
  const [f, setF] = useState(() => ({
    kind: conn?.kind ?? 'github',
    name: conn?.name ?? '',
    url: conn?.url ?? '',
    method: AUTH[conn?.kind ?? 'github'][0],
    token: '',
    username: '',
    password: '',
    replaceAuth: !conn,
    webhookSecret: '',
    replaceSecret: !conn,
    triggerMode: conn?.triggerMode ?? 'webhook',
    pollIntervalSeconds: String(conn?.pollIntervalSeconds ?? 60),
    reportStatus: conn ? Boolean(conn.reportStatus) : true,
  }));
  const act = useAction();
  const set = (k) => (e) => setF({ ...f, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const git = GIT_KINDS.includes(f.kind);
  const fromWebhook = conn && conn.triggerMode === 'webhook' && f.triggerMode !== 'webhook';

  const submit = async () => {
    const body = connectionBody(conn, f, project);
    const call = conn ? () => api(`/api/connections/${conn.id}`, { method: 'PATCH', body }) : () => api('/api/connections', { method: 'POST', body });
    if (await act.run(call)) onClose(f.name);
  };

  return (
    <SideSheet
      title={conn ? `Edit ${conn.name}` : 'New connection'}
      onClose={() => onClose(null)}
      onSubmit={submit}
      submitLabel={conn ? 'Save connection' : 'Create connection'}
      busy={act.busy}
      error={act.error}
    >
      {conn ? (
        <p className="muted">Kind {conn.kind}. The kind cannot change.</p>
      ) : (
        <Field label="Kind">
          <select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value, method: AUTH[e.target.value][0], reportStatus: e.target.value !== 'generic-git' })}>
            {KINDS.map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Name">
        <input required maxLength={100} value={f.name} onChange={set('name')} />
      </Field>
      <Field label="URL" hint={git ? "The host's base address, not a repository, for example https://git.example.internal." : 'An https address.'}>
        <input type="url" required value={f.url} onChange={set('url')} />
      </Field>

      {f.replaceAuth ? (
        <AuthFields f={f} set={set} />
      ) : (
        <Secret label="Credentials" onReplace={() => setF({ ...f, replaceAuth: true })} />
      )}
      {conn && f.url !== conn.url && !f.replaceAuth && <p className="warn">A new URL needs new credentials. Replace them too.</p>}

      {git && (
        <>
          <Field label="Trigger mode" hint="Use poll only when the git host cannot reach this server.">
            <select value={f.triggerMode} onChange={set('triggerMode')}>
              <option>webhook</option>
              <option>poll</option>
              <option>both</option>
            </select>
          </Field>
          {fromWebhook && (
            <p className="warn">
              The first poll records the current branches and pull requests and starts no runs.
              {f.triggerMode === 'poll' && ' Pushes before the first poll are not built. Switch to both first.'}
            </p>
          )}
          {f.triggerMode !== 'webhook' && (
            <Field label="Poll interval in seconds" hint="At least 30. Default 60.">
              <input type="number" min={30} value={f.pollIntervalSeconds} onChange={set('pollIntervalSeconds')} />
            </Field>
          )}
          {webhooked(f.triggerMode) &&
            (f.replaceSecret ? (
              <>
                <Field label="Webhook secret" hint={conn ? 'Leave empty to remove the secret.' : undefined}>
                  <input type="password" autoComplete="off" value={f.webhookSecret} onChange={set('webhookSecret')} />
                </Field>
                {!f.webhookSecret && <p className="warn">Without a webhook secret the connection accepts no delivery.</p>}
              </>
            ) : (
              <Secret label="Webhook secret" onReplace={() => setF({ ...f, replaceSecret: true })} />
            ))}
          {f.kind !== 'generic-git' && (
            <>
              <label className="check">
                <input type="checkbox" checked={f.reportStatus} onChange={set('reportStatus')} />
                Report run status to the git host
              </label>
              {!f.reportStatus && <p className="hint">Remove the check from branch protection, or pending checks block merges.</p>}
            </>
          )}
        </>
      )}
    </SideSheet>
  );
}

// Secret is a stored write-only value: "Set" and Replace, never the value.
function Secret({ label, onReplace }) {
  return (
    <div className="field">
      <span className="field-label">{label}</span>
      <span className="secret">
        Set
        <button type="button" className="text" aria-label={`Replace ${label.toLowerCase()}`} onClick={onReplace}>
          Replace
        </button>
      </span>
    </div>
  );
}

function AuthFields({ f, set }) {
  const methods = AUTH[f.kind];
  return (
    <>
      {methods.length > 1 && (
        <Field label="Authentication">
          <select value={f.method} onChange={set('method')}>
            {methods.map((m) => (
              <option key={m} value={m}>
                {METHODS[m]}
              </option>
            ))}
          </select>
        </Field>
      )}
      {f.method === 'token' && (
        <Field label="Token" hint={GIT_KINDS.includes(f.kind) ? 'Read access to the repositories, and status write when reporting status.' : undefined}>
          <input type="password" autoComplete="off" value={f.token} onChange={set('token')} />
        </Field>
      )}
      {f.method === 'basic' && (
        <>
          <Field label="Username">
            <input autoComplete="off" value={f.username} onChange={set('username')} />
          </Field>
          <Field label="Password">
            <input type="password" autoComplete="off" value={f.password} onChange={set('password')} />
          </Field>
        </>
      )}
    </>
  );
}
