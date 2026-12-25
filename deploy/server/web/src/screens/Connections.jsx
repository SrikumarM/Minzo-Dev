// SPDX-License-Identifier: Apache-2.0
//
// Connections (docs/web-ui.md section 11): the project's connections, created and edited in a
// dialog. auth and the webhook secret are write-only: the edit form shows "Set" with Replace and
// never a value.
import { useEffect, useRef, useState } from 'react';
import { api } from '../lib/api.js';
import { AUTH, CLOUD_PROVIDERS, GIT_KINDS, PROVIDER_FIELDS, PROVIDER_LABELS, connectionBody, kindGroups, kindOf } from '../lib/admin.js';
import { useAction, usePoll } from '../hooks.js';
import { CopyButton } from '../ui/Copy.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { Dots } from '../ui/Dots.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { Icon } from '../ui/Icon.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { Popover } from '../ui/Popover.jsx';
import { CHECK, Field, LABEL } from '../ui/Field.jsx';
import { Empty } from '../ui/Empty.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { useToast } from '../ui/Toast.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { everyPage } from '../lib/dashboard.js';

const METHODS = { token: 'Token', basic: 'Username and password', none: 'None, a public repository', kubeconfig: 'Kubeconfig', sshkey: 'Username and private key', headers: 'Headers only' };
// the kinds the server can test before saving: those with a repository list (gitprovider.Listable)
const TESTABLE = ['github', 'gitlab', 'ms-git-repos'];
const webhooked = (mode) => mode === 'webhook' || mode === 'both';
const dash = <span className="text-ink-2">-</span>;
// a sentence the form says about the choice above it: a warning, or a quiet hint
const WARN = 'mb-3.5 rounded-ctl bg-warn-tint px-3 py-2 text-sm text-warn';
const HINT = '-mt-1.5 mb-3.5 text-sm text-ink-2';
const providerLabel = (p) => PROVIDER_LABELS[p] ?? p;

// The cloud credential fields, in form order per provider. privateKey is a key, shown as a textarea.
const CLOUD_FIELDS = {
  accessKeyId: { label: 'Access key ID' },
  secretAccessKey: { label: 'Secret access key', secret: true },
  sessionToken: { label: 'Session token', secret: true, hint: 'Optional, for temporary credentials.' },
  roleArn: { label: 'Role ARN', hint: 'Optional. Assume this role; leave the keys empty to assume it with the agent’s own credentials.' },
  externalId: { label: 'External ID', hint: 'Optional, paired with a role ARN.' },
  tenantId: { label: 'Tenant ID' },
  clientId: { label: 'Client ID' },
  clientSecret: { label: 'Client secret', secret: true },
  subscriptionId: { label: 'Subscription ID', hint: 'Optional default subscription.' },
  userOcid: { label: 'User OCID' },
  tenancyOcid: { label: 'Tenancy OCID' },
  fingerprint: { label: 'Key fingerprint' },
  privateKey: { label: 'Private key', secret: true, area: true, hint: 'The API signing key in PEM.' },
};

export default function Connections({ project, session }) {
  const list = usePoll(() => everyPage('/api/connections'), 15000);
  // Every kind's label and notes come from the server, which is the only side allowed to name a
  // host product (ADR 0026); the list loads once and a kind stands in for its own label until it
  // arrives.
  const kinds = usePoll(() => api('/api/connection-kinds')).data?.items ?? [];
  const [editing, setEditing] = useState(null); // {} for a new connection
  const [deleting, setDeleting] = useState(null);
  const [search, setSearch] = useState('');
  const toast = useToast();
  const edit = session.can('connections.edit', project);
  const remove = session.can('connections.delete', project);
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
      <Panel
        poll={list}
        empty={(d) => mine(d).length === 0}
        emptyText={`No connections in ${project}. Create one so pipelines can read a git host or a registry.`}
      >
        {(d) => (
          <>
            <Toolbar searchLabel="Search connections" search={search} onSearch={setSearch} count={`${shown(d).length} of ${mine(d).length}`} />
            <Pager items={shown(d)} pkey="connections">
              {(rows) => (
            <Table label="Connections" head={['Name', 'Kind', 'Trigger mode', 'Webhook URL', 'Poll health', 'Status health', ...(edit || remove ? [''] : [])]}>
              {rows.map((c) => (
                <tr key={c.id}>
                  <td>
                    <span className="font-semibold">{c.name}</span>
                    <span className="block text-[12.5px] break-all text-ink-2">{c.url}</span>
                  </td>
                  <td>
                    {kindOf(kinds, c.kind).label}
                    {c.provider && <span className="block text-[12.5px] text-ink-2">{providerLabel(c.provider)}</span>}
                  </td>
                  <td>
                    <span className="inline-flex items-center gap-1.5">
                      {c.triggerMode ?? dash}
                      {c.webhookSilent && (
                        <Problem label="No webhook received" text="The host has not called this server since a pipeline was added. If the host cannot reach it, for example a cloud host and an internal server, edit the connection and choose poll." />
                      )}
                    </span>
                  </td>
                  <td>
                    {webhooked(c.triggerMode) ? (
                      <span className="grid justify-items-start gap-1">
                        <span className="font-mono text-xs break-all">{c.webhookUrl}</span>
                        <CopyButton text={c.webhookUrl} label={`Copy webhook URL of ${c.name}`} icon />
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
                  {(edit || remove) && (
                    <td className="text-right">
                      <span className="inline-flex items-center justify-end gap-1">
                        {edit && <IconButton icon="rename" label={`Edit ${c.name}`} onClick={() => setEditing(c)} />}
                        {remove && <IconButton icon="trash" label={`Delete ${c.name}`} danger onClick={() => setDeleting(c)} />}
                      </span>
                    </td>
                  )}
                </tr>
              ))}
            </Table>
              )}
            </Pager>
            {shown(d).length === 0 && <Empty>No connection matches {search.trim()}.</Empty>}
          </>
        )}
      </Panel>
      {deleting && (
        <Confirm
          title={`Delete connection ${deleting.name}?`}
          label="Delete connection"
          path={`/api/connections/${deleting.id}`}
          text={`Its stored credentials and webhook secret are removed. A connection that a pipeline uses cannot be deleted: delete or move those pipelines first.`}
          onClose={(changed) => {
            setDeleting(null);
            if (changed) {
              toast(`Connection ${deleting.name} deleted`);
              list.reload();
            }
          }}
        />
      )}
      {editing && (
        <ConnectionForm
          conn={editing.id ? editing : null}
          project={project}
          kinds={kinds}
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
  if (!s.lastPollAt) return <span className="text-ink-2">Not polled yet</span>;
  // Healthy: a green lamp beside the time, so success reads at a glance (the colour never stands alone).
  return (
    <span className="inline-flex items-center gap-1.5 text-sm whitespace-nowrap">
      <Icon name="succeeded" size={13} />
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
  return <Chip lamp="succeeded">Delivering</Chip>;
}

// Problem: a red "!" icon alone; clicking it opens a popover with the error's label, the full
// message and an X to close, so a long error never crowds the row.
function Problem({ label, text }) {
  const btn = useRef(null);
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        ref={btn}
        type="button"
        className="text text-bad align-middle"
        aria-label={`${label}. Show the error`}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Glyph name="alert" size={15} />
      </button>
      <Popover open={open} anchor={btn} onClose={() => setOpen(false)} align="start" limit={320} className="max-w-sm p-3">
        <div className="flex items-start justify-between gap-2">
          <span className="font-semibold text-bad">{label}</span>
          <button type="button" className="icon" aria-label="Close" onClick={() => setOpen(false)}>
            <Glyph name="close" />
          </button>
        </div>
        <p className="mt-1.5 font-mono text-xs break-words whitespace-pre-wrap text-ink-2">{text}</p>
      </Popover>
    </>
  );
}

function ConnectionForm({ conn, project, kinds, onClose }) {
  const [f, setF] = useState(() => ({
    kind: conn?.kind ?? 'github',
    name: conn?.name ?? '',
    url: conn?.url ?? '',
    method: AUTH[conn?.kind ?? 'github'][0],
    token: '',
    username: '',
    password: '',
    kubeconfig: '',
    caCert: '',
    insecure: false,
    privateKey: '',
    passphrase: '',
    knownHosts: '',
    winrmAuth: 'Negotiate',
    useHttps: true,
    thumbprint: '',
    headers: '',
    // cloud
    provider: conn?.provider ?? 'aws',
    defaultRegion: conn?.defaultRegion ?? '',
    ambient: false,
    accessKeyId: '',
    secretAccessKey: '',
    sessionToken: '',
    roleArn: '',
    externalId: '',
    tenantId: '',
    clientId: '',
    clientSecret: '',
    subscriptionId: '',
    userOcid: '',
    tenancyOcid: '',
    fingerprint: '',
    replaceAuth: !conn,
    webhookSecret: '',
    replaceSecret: !conn,
    triggerMode: conn?.triggerMode ?? 'webhook',
    pollIntervalSeconds: String(conn?.pollIntervalSeconds ?? 60),
    reportStatus: conn ? Boolean(conn.reportStatus) : true,
  }));
  const act = useAction();
  const test = useAction();
  const [tested, setTested] = useState(false); // the last test passed; cleared when its inputs change
  useEffect(() => {
    setTested(false);
    test.clear();
  }, [f.kind, f.url, f.method, f.token, f.username, f.password]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k) => (e) => setF({ ...f, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const git = GIT_KINDS.includes(f.kind);
  // The kinds this form can offer: a kind the server lists needs its credential fields written
  // here (AUTH) before it can be created, and with no list at hand the stored kinds stand in for
  // themselves, so a failed kinds read still leaves a usable form.
  const choices = kinds.length ? kinds.filter((k) => AUTH[k.kind]) : Object.keys(AUTH).map((kind) => ({ kind, label: kind, git: GIT_KINDS.includes(kind) }));
  const fromWebhook = conn && conn.triggerMode === 'webhook' && f.triggerMode !== 'webhook';
  const urlHint = git
    ? "The host's base address, not a repository, for example https://git.example.internal."
    : f.kind === 'ssh'
      ? 'ssh://host, or ssh://host:port when the port is not 22.'
      : f.kind === 'winrm'
        ? 'winrm://host, or winrm://host:port when the port is not 5986 for HTTPS or 5985 for HTTP.'
        : 'An https address.';

  const canTest = TESTABLE.includes(f.kind) && f.replaceAuth && f.url && (f.method === 'token' ? f.token : f.username && f.password);
  const runTest = async () => {
    const { kind, url, auth } = connectionBody(null, f, project);
    setTested(Boolean(await test.run(() => api('/api/connections/test', { method: 'POST', body: { project, kind, url, auth } }))));
  };

  const submit = async () => {
    const body = connectionBody(conn, f, project);
    const call = conn ? () => api(`/api/connections/${conn.id}`, { method: 'PATCH', body }) : () => api('/api/connections', { method: 'POST', body });
    if (await act.run(call)) onClose(f.name);
  };

  return (
    <Dialog
      title={conn ? `Edit ${conn.name}` : 'New connection'}
      onClose={() => onClose(null)}
      onSubmit={submit}
      submitLabel={conn ? 'Save connection' : 'Create connection'}
      busy={act.busy}
      error={act.error}
    >
      {conn ? (
        <>
          <p className="mb-1.5 text-ink-2">Kind {kindOf(kinds, conn.kind).label}. The kind cannot change.</p>
          <p className={HINT.replace('-mt-1.5 ', '')}>{kindOf(kinds, conn.kind).details}</p>
        </>
      ) : (
        <>
          <Field label="Kind" hint={kindOf(kinds, f.kind).description}>
            <select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value, method: AUTH[e.target.value][0], reportStatus: e.target.value !== 'generic-git' })}>
              {kindGroups(choices).map(([group, groupKinds]) => (
                <optgroup key={group} label={group}>
                  {groupKinds.map((k) => (
                    <option key={k.kind} value={k.kind}>
                      {k.label}
                    </option>
                  ))}
                </optgroup>
              ))}
            </select>
          </Field>
          {/* The hint above describes the kind in hand; the whole list is a page of its own, so the
              choice can be made by comparing rather than by selecting each kind to read about it.
              It opens in a new tab because this form may already hold typed credentials, which
              leaving the page would throw away. */}
          <p className="-mt-1.5 mb-3.5 text-sm">
            <a className="font-semibold text-live" href="/connections/kinds" target="_blank" rel="noopener noreferrer">
              Which kind do I need? <span className="font-normal text-ink-2">(opens in a new tab)</span>
            </a>
          </p>
        </>
      )}
      <Field label="Name">
        <input required maxLength={100} value={f.name} onChange={set('name')} />
      </Field>
      {f.kind === 'cloud' ? (
        <>
          {conn ? (
            <p className="mb-3.5 text-ink-2">Provider {providerLabel(conn.provider)}. The provider cannot change.</p>
          ) : (
            <Field label="Provider" hint="Which cloud this connects to. It cannot change later: the credentials below are read for this provider.">
              <select value={f.provider} onChange={set('provider')}>
                {CLOUD_PROVIDERS.map((p) => (
                  <option key={p} value={p}>
                    {providerLabel(p)}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Default region" hint="Optional. A task's region input overrides it.">
            <input autoComplete="off" value={f.defaultRegion} onChange={set('defaultRegion')} />
          </Field>
        </>
      ) : (
        <Field label="URL" hint={urlHint}>
          <input type="url" required value={f.url} onChange={set('url')} />
        </Field>
      )}

      {f.replaceAuth ? (
        <AuthFields f={f} set={set} />
      ) : (
        <Secret label="Credentials" onReplace={() => setF({ ...f, replaceAuth: true })} />
      )}
      {conn && f.url !== conn.url && !f.replaceAuth && <p className={WARN}>A new URL needs new credentials. Replace them too.</p>}
      {canTest && (
        <div className="mb-3.5 flex flex-wrap items-center gap-3" role="status">
          <button type="button" disabled={test.busy || act.busy} onClick={runTest}>
            {test.busy && <Dots />}
            {test.busy ? 'Testing' : 'Test connection'}
          </button>
          {tested && <span className="text-sm text-ok">Connected. The host accepted the URL and credentials.</span>}
          {test.error && <span className="text-sm text-bad">{test.error.message}</span>}
        </div>
      )}

      {git && (
        <>
          <Field label="Trigger mode" hint="webhook: the host calls this server. poll: this server asks the host, for a host that cannot reach it (a cloud host and an internal server). both: webhooks start runs and polling catches what they miss.">
            <select value={f.triggerMode} onChange={set('triggerMode')}>
              <option>webhook</option>
              <option>poll</option>
              <option>both</option>
            </select>
          </Field>
          {fromWebhook && (
            <p className={WARN}>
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
                {!f.webhookSecret && <p className={WARN}>Without a webhook secret the connection accepts no delivery.</p>}
              </>
            ) : (
              <Secret label="Webhook secret" onReplace={() => setF({ ...f, replaceSecret: true })} />
            ))}
          {f.kind !== 'generic-git' && (
            <>
              <label className={CHECK}>
                <input type="checkbox" checked={f.reportStatus} onChange={set('reportStatus')} />
                Report run status to the git host
              </label>
              {!f.reportStatus && <p className={HINT}>Remove the check from branch protection, or pending checks block merges.</p>}
            </>
          )}
        </>
      )}
    </Dialog>
  );
}

// Secret is a stored write-only value: "Set" and Replace, never the value. "Set" and the button
// stay the only children of their span; the settings flow reads its text.
function Secret({ label, onReplace }) {
  return (
    <div className="mb-3.5 flex flex-col gap-[5px]">
      <span className={LABEL}>{label}</span>
      <span className="flex min-h-9 items-center justify-between gap-3 rounded-ctl bg-tint px-2.5 font-semibold">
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
  if (f.kind === 'cloud') {
    return (
      <>
        <label className={CHECK}>
          <input type="checkbox" checked={f.ambient} onChange={set('ambient')} />
          Use the agent's own cloud identity (instance role or managed identity)
        </label>
        {f.ambient ? (
          <p className={HINT}>No credentials are stored. The agent must run where it already has a {providerLabel(f.provider)} identity.</p>
        ) : (
          (PROVIDER_FIELDS[f.provider] ?? []).map((k) => {
            const c = CLOUD_FIELDS[k];
            return (
              <Field key={k} label={c.label} hint={c.hint}>
                {c.area ? (
                  <textarea rows={6} autoComplete="off" spellCheck={false} value={f[k]} onChange={set(k)} />
                ) : (
                  <input type={c.secret ? 'password' : 'text'} autoComplete="off" value={f[k]} onChange={set(k)} />
                )}
              </Field>
            );
          })
        )}
      </>
    );
  }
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
      {f.kind === 'kubernetes' && f.method === 'token' && (
        <>
          <Field label="CA certificate" hint="The API server's CA certificate in PEM. Leave empty when a public CA signed it.">
            <textarea rows={4} autoComplete="off" value={f.caCert} onChange={set('caCert')} />
          </Field>
          {!f.caCert && (
            <label className={CHECK}>
              <input type="checkbox" checked={f.insecure} onChange={set('insecure')} />
              Skip the server certificate check
            </label>
          )}
        </>
      )}
      {f.method === 'kubeconfig' && (
        <Field label="Kubeconfig" hint="The whole file. Its current context is the one used.">
          <textarea rows={6} autoComplete="off" spellCheck={false} value={f.kubeconfig} onChange={set('kubeconfig')} />
        </Field>
      )}
      {(f.method === 'basic' || f.method === 'sshkey') && (
        <Field label="Username">
          <input autoComplete="off" value={f.username} onChange={set('username')} />
        </Field>
      )}
      {f.method === 'basic' && (
        <Field label="Password">
          <input type="password" autoComplete="off" value={f.password} onChange={set('password')} />
        </Field>
      )}
      {f.method === 'sshkey' && (
        <>
          <Field label="Private key" hint="The whole key in PEM or OpenSSH format.">
            <textarea rows={6} autoComplete="off" spellCheck={false} value={f.privateKey} onChange={set('privateKey')} />
          </Field>
          <Field label="Passphrase" hint="Leave empty when the key has none.">
            <input type="password" autoComplete="off" value={f.passphrase} onChange={set('passphrase')} />
          </Field>
        </>
      )}
      {f.kind === 'ssh' && (
        <>
          <Field label="Known hosts" hint="known_hosts lines for the host, which pin its key. Without them the agent accepts the key it first sees.">
            <textarea rows={3} autoComplete="off" spellCheck={false} value={f.knownHosts} onChange={set('knownHosts')} />
          </Field>
          {!f.knownHosts && <p className={WARN}>Without known hosts, a machine in the middle can take the login once.</p>}
        </>
      )}
      {f.kind === 'winrm' && (
        <>
          <p className={HINT}>Write a local account of a machine outside a domain as .\user or HOST\user.</p>
          <Field label="Windows authentication" hint="Negotiate uses Kerberos in a domain and NTLM outside one. Basic sends the password itself, so it needs HTTPS and no thumbprint.">
            <select value={f.winrmAuth} onChange={set('winrmAuth')}>
              {['Negotiate', 'Kerberos', 'Basic'].map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </Field>
          <label className={CHECK}>
            <input type="checkbox" checked={f.useHttps} onChange={set('useHttps')} />
            Use HTTPS
          </label>
          {f.useHttps ? (
            <Field
              label="Certificate thumbprint (optional)"
              hint="The SHA-1 or SHA-256 thumbprint of the machine's HTTPS certificate, as Windows shows it. With one, the agent accepts exactly that certificate, self-signed or not; without one, the certificate must come from a CA the agent trusts."
            >
              <input autoComplete="off" spellCheck={false} value={f.thumbprint} onChange={set('thumbprint')} />
            </Field>
          ) : (
            <p className={WARN}>Over HTTP the machine is not proven, and the agent must list it in TrustedHosts.</p>
          )}
        </>
      )}
      {f.kind === 'generic' && (
        <Field
          label={f.method === 'headers' ? 'Headers' : 'Headers (optional)'}
          hint="One Name: value per line, such as X-Api-Key: abc123. Sent with every HttpRequest call, and masked in logs."
        >
          <textarea rows={3} autoComplete="off" spellCheck={false} value={f.headers} onChange={set('headers')} />
        </Field>
      )}
    </>
  );
}
