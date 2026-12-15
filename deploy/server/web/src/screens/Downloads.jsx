// SPDX-License-Identifier: Apache-2.0
//
// Downloads (ADR 0041, ADR 0058): three tabs on one screen, all judged by binaries.view (rebrand
// part B, split off agents.view) and in the nav. Packages lists what the server offers now (GET /api/agent-packages);
// Quick install holds the install commands with this server's address; Versions lists the uploaded
// versions (GET /api/agent-versions) and is where a new agent build is published, which used to mean
// rebuilding the server image (TD-270).
// Design: nothing new. The Tokens pattern -- a page header with the tab's action, a Panel with a
// Table, a Dialog for the form, Confirm for the delete -- plus the drop zone, which is the only
// new shape on the screen and is backed by a real file input so it is not the only way in.
import { useRef, useState } from 'react';
import { api, ApiError } from '../lib/api.js';
import { namesHelp, parseName, uploadError } from '../lib/agentVersions.js';
import { hasBinaries, installCommands, kind, platform, sizeText } from '../lib/downloads.js';
import { usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { Confirm } from '../ui/Confirm.jsx';
import { CopyButton } from '../ui/Copy.jsx';
import { Diagnostics } from '../ui/Diagnostics.jsx';
import { Dialog } from '../ui/Dialog.jsx';
import { Glyph } from '../ui/Glyph.jsx';
import { IconButton } from '../ui/IconButton.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { H3, Panel } from '../ui/Panel.jsx';
import { LinkTabs } from '../ui/Tabs.jsx';
import { Table } from '../ui/Table.jsx';
import { Time } from '../ui/Time.jsx';
import { Tip } from '../ui/Tip.jsx';
import { useToast } from '../ui/Toast.jsx';

const CODE = 'mb-3 overflow-x-auto rounded-ctl bg-tint px-3.5 py-[11px] font-mono text-sm whitespace-pre';
const HEADER = 'Agent packages this server offers. Install one on a machine to run jobs on it.';

// showInstall gates the Quick install tab: it is left out when the server offers no binaries to
// install (its commands would fetch one this server lacks). Undefined keeps it, so the tab does not
// flicker while the packages list is still loading.
function DownloadTabs({ current, showInstall = true }) {
  const tabs = [
    { id: 'packages', label: 'Packages', href: '/agents/binaries' },
    showInstall && { id: 'install', label: 'Quick install', href: '/agents/binaries/install' },
    { id: 'versions', label: 'Versions', href: '/agents/binaries/versions' },
  ].filter(Boolean);
  return <LinkTabs label="Agent binaries" value={current} tabs={tabs} />;
}

// installable reports whether to show the Quick install tab from a packages poll: true until the
// list has loaded, then only when it holds a binary (not just install scripts).
const installable = (list) => (list.data ? hasBinaries(list.data.items) : true);

export default function Downloads() {
  const list = usePoll(() => api('/api/agent-packages'), 60000);
  return (
    <>
      <PageHeader title="Agent binaries" description={HEADER} />
      <DownloadTabs current="packages" showInstall={installable(list)} />
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="The server has no agent packages. Upload one on the Versions tab, or put the build-agents.sh output in its agents folder (see docs/agents.md)."
      >
        {(d) => (
          <Table label="Agent packages" head={['Package', 'Platform', 'Version', { label: 'Size', num: true }, 'SHA-256', '']}>
            {/* Install scripts are hidden here; the commands on the Quick install tab fetch them. */}
            {d.items.filter((p) => kind(p.name) !== 'Install script').map((p) => (
              <tr key={p.name}>
                <td>
                  <div className="font-semibold [overflow-wrap:anywhere]">{p.name}</div>
                  <div className="text-sm text-ink-2">{kind(p.name)}</div>
                </td>
                <td>{platform(p)}</td>
                <td>{p.version || '-'}</td>
                <td className="num whitespace-nowrap">{sizeText(p.size)}</td>
                <td>
                  <div className="flex items-center gap-2">
                    <code className="text-sm" title={p.sha256}>
                      {p.sha256.slice(0, 12)}
                    </code>
                    <CopyButton text={p.sha256} label={`Copy SHA-256 of ${p.name}`} icon />
                  </div>
                </td>
                <td className="w-px text-right whitespace-nowrap">
                  <span className="inline-flex items-center justify-end gap-1">
                    <CopyButton text={`${location.origin}/download/${p.name}`} label={`Copy download URL of ${p.name}`} row />
                    <Tip label={`Download ${p.name}`}>
                      <a className="icon h-8 min-h-8 w-8" href={'/download/' + p.name} download aria-label={`Download ${p.name}`}>
                        <Glyph name="downloads" />
                      </a>
                    </Tip>
                  </span>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
    </>
  );
}

// QuickInstall is the Quick install tab: the documented install flow with this server's address
// filled in, which is all a new machine needs. The address comes from the packages listing, so the
// tab polls it even though it lists nothing.
export function QuickInstall() {
  const list = usePoll(() => api('/api/agent-packages'), 60000);
  const show = installable(list);
  const cmds = installCommands(list.data?.serverUrl || location.origin);
  return (
    <>
      <PageHeader title="Agent binaries" description={HEADER} />
      <DownloadTabs current="install" showInstall={show} />
      <h2 className={H3}>Quick install</h2>
      {!show && list.data ? (
        <p className="max-w-[72ch] text-ink-2">
          This server offers no agent binary to install yet, so there is nothing to install. Upload one on the <a href="/agents/binaries/versions">Versions</a>{' '}
          tab, then the install commands appear here.
        </p>
      ) : (
        <>
      <p className="mb-3 max-w-[72ch] text-ink-2">
        The command downloads the agent from this server, checks its SHA-256, then prompts for the pool and a registration token
        (create one on <a href="/agents/tokens">Tokens</a>). The token is read hidden, so it never lands in your shell history.
      </p>
      {[['Linux (run as root)', cmds.linux], ['Windows (elevated PowerShell)', cmds.windows]].map(([title, text]) => (
        <div key={title}>
          <h3 className="mb-1 font-semibold">{title}</h3>
          <pre className={CODE} aria-label={title + ' install commands'}>{text}</pre>
          <p className="mb-5">
            <CopyButton text={text} label={`Copy ${title} install commands`} />
          </p>
        </div>
      ))}
        </>
      )}
    </>
  );
}

// AgentVersions is the Versions tab: every uploaded version with what the fleet does with it, and
// the upload and delete actions for a holder of binaries.manage.
export function AgentVersions({ session }) {
  const list = usePoll(() => api('/api/agent-versions'), 15000);
  const packages = usePoll(() => api('/api/agent-packages'), 60000); // only to gate the Quick install tab
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState(null);
  const [failed, setFailed] = useState(null);
  const toast = useToast();
  const manage = session.can('binaries.manage');
  // makeDefault sets (or with "" clears) the version the install scripts download.
  const makeDefault = async (version) => {
    setFailed(null);
    try {
      await api('/api/agent-versions/default', { method: 'PUT', body: { version } });
      toast(version ? `Installs now get version ${version}` : 'Installs now get the newest version');
    } catch (e) {
      setFailed(e); // errors stay beside the list, not in a toast (docs/web-ui.md section 19)
    }
    list.reload();
  };
  const add = manage && (
    <button type="button" className="primary" onClick={() => setUploading(true)}>
      Upload version
    </button>
  );
  return (
    <>
      <PageHeader title="Agent binaries" description={HEADER} actions={add} />
      <DownloadTabs current="versions" showInstall={installable(packages)} />
      <p className="mb-3 text-sm text-ink-2">The install scripts and the fleet update offer use the default version, or the newest one when none is set.</p>
      <Diagnostics error={failed} />
      <Panel
        poll={list}
        empty={(d) => d.items.length === 0}
        emptyText="No agent version has been uploaded. The server offers the binaries its image was built with until one is."
      >
        {(d) => (
          <Table label="Agent versions" head={['Version', 'Files', 'Fleet', 'Uploaded', ...(manage ? [''] : [])]}>
            {d.items.map((v) => (
              <tr key={v.version}>
                <td className="align-top">
                  <span className="font-semibold">{v.version}</span>
                  {v.default && (
                    <div className="mt-1">
                      <Chip lamp="succeeded">Default</Chip>
                    </div>
                  )}
                </td>
                <td>
                  {v.files.length === 0 ? (
                    <span className="text-sm text-ink-2">none</span>
                  ) : (
                    <ul className="space-y-1">
                      {v.files.map((f) => (
                        <li key={f.name} className="flex items-center gap-2">
                          <span className="text-sm text-ink-2 [overflow-wrap:anywhere]">{f.name}</span>
                          {manage && (
                            <IconButton icon="trash" danger label={`Delete ${f.name} of version ${v.version}`} onClick={() => setDeleting({ version: v.version, file: f })} />
                          )}
                        </li>
                      ))}
                    </ul>
                  )}
                </td>
                <td className="align-top">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="whitespace-nowrap">{v.running} running</span>
                    {v.updating > 0 && <Chip lamp="running">{v.updating} updating</Chip>}
                    {v.failed > 0 && <Chip lamp="failed">{v.failed} failed</Chip>}
                  </div>
                </td>
                <td className="align-top whitespace-nowrap">
                  <Time iso={v.createdAt} />
                  {v.createdBy && <div className="text-sm text-ink-2">{v.createdBy}</div>}
                </td>
                {manage && (
                  <td className="w-px align-top whitespace-nowrap text-right">
                    <button type="button" onClick={() => makeDefault(v.default ? '' : v.version)}>
                      {v.default ? 'Clear default' : 'Set as default'}
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      {v4Note(list.data?.items)}
      {uploading && (
        <UploadVersion
          onClose={(done) => {
            setUploading(false);
            if (done) list.reload();
          }}
        />
      )}
      {deleting && (
        <Confirm
          title={`Delete ${deleting.file.name}?`}
          label="Delete file"
          path={`/api/agent-versions/${encodeURIComponent(deleting.version)}/${encodeURIComponent(deleting.file.name)}`}
          text={
            `${deleting.file.name} is removed from version ${deleting.version}, so agents of that platform can no longer be ` +
            `updated or rolled back to it. Agents already running it keep running. This cannot be undone.`
          }
          onClose={(done) => {
            setDeleting(null);
            if (done) list.reload();
          }}
        />
      )}
    </>
  );
}

// v4Note warns while only one version is held: there is nothing to roll back to, and the copy the
// server image shipped stops being offered as soon as a version is uploaded.
function v4Note(items) {
  if (!items || items.length !== 1) return null;
  return (
    <p className="mt-3 max-w-[72ch] text-ink-2">
      This is the only uploaded version, so there is nothing to roll an agent back to. Uploading the version the fleet runs today gives you one.
    </p>
  );
}

// uploadAgentFile posts one file to POST /api/agent-versions/{name}, which api() does not send:
// the body is the file itself, not JSON.
async function uploadAgentFile(file) {
  let res;
  try {
    res = await fetch('/api/agent-versions/' + encodeURIComponent(file.name), {
      method: 'POST',
      headers: { 'X-Requested-With': 'minzo', 'Content-Type': 'application/octet-stream' },
      body: file,
    });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection, then retry.');
  }
  const data = await res.json().catch(() => null);
  if (res.ok) return data;
  const m = data?.error?.message ?? `the server answered HTTP ${res.status}`;
  throw new ApiError(res.status, data?.error?.code ?? '', m.charAt(0).toUpperCase() + m.slice(1) + '.');
}

// UploadVersion takes the files of one version, by drop or by the file input. Names are parsed
// here, so a name the server would refuse never leaves the page.
function UploadVersion({ onClose }) {
  const [files, setFiles] = useState([]);
  const [over, setOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState(null); // [{name, error}]
  const input = useRef(null);

  const take = (list) => {
    const picked = [...list];
    setResults(null);
    setFiles(picked.map((f) => ({ file: f, error: uploadError(f), parsed: parseName(f.name) })));
  };
  const ok = files.filter((f) => !f.error);
  const submit = async () => {
    setBusy(true);
    const out = [];
    for (const f of ok) {
      try {
        await uploadAgentFile(f.file);
        out.push({ name: f.file.name, error: null });
      } catch (e) {
        out.push({ name: f.file.name, error: e.message });
      }
    }
    setBusy(false);
    setResults(out);
    if (out.every((r) => !r.error)) onClose(true);
  };
  const versions = [...new Set(ok.map((f) => f.parsed.version))];

  return (
    <Dialog
      title="Upload agent version"
      onClose={() => onClose(results?.some((r) => !r.error) ?? false)}
      onSubmit={submit}
      submitLabel={ok.length > 1 ? `Upload ${ok.length} files` : 'Upload'}
      submitDisabled={ok.length === 0}
      busy={busy}
    >
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          take(e.dataTransfer.files);
        }}
        className={`mb-3.5 rounded-ctl border-2 border-dashed p-6 text-center ${over ? 'border-ink bg-tint' : 'border-ink-3'}`}
      >
        <p className="mb-2">Drop the files of one agent version here.</p>
        <button type="button" onClick={() => input.current?.click()}>
          Choose files
        </button>
        <input ref={input} type="file" multiple className="hidden" onChange={(e) => take(e.target.files)} />
      </div>

      <p className="mb-2 text-sm text-ink-2">
        Each file carries its version in its name, one of: <code>{namesHelp()}</code>. A version is up to four numbers with an optional suffix, such as{' '}
        <code>1.4.0</code> or <code>1.4.0-rc1</code>. At most 256 MiB per file.
      </p>
      <p className="mb-2 text-sm text-ink-2">
        <strong>The version in the name is taken on trust until an agent checks it.</strong> The binaries carry no version inside them, so this server can
        only check the name and the file&rsquo;s leading bytes. The first agent told to update runs the new binary and refuses it if it reports a different
        version, keeping its old one and reporting the failure, which shows as a failure count on the version row. Watch that count before updating the rest
        of the fleet.
      </p>
      <p className="mb-3.5 text-sm text-ink-2">
        Nothing checks the install scripts or the <code>.tar.gz</code> at all: no agent ever runs them, and a new machine fetches{' '}
        <code>install-agent.sh</code> from this server and runs it as root. Its published SHA-256 comes from this server too, so it proves only that the
        download was not altered in transit. Upload files you built yourself.
      </p>

      {files.length > 0 && (
        <Table label="Chosen files" head={['File', 'Version', { label: 'Size', num: true }, 'Status']}>
          {files.map((f) => {
            const done = results?.find((r) => r.name === f.file.name);
            return (
              <tr key={f.file.name}>
                <td className="[overflow-wrap:anywhere]">{f.file.name}</td>
                <td>{f.parsed?.version ?? '-'}</td>
                <td className="num whitespace-nowrap">{sizeText(f.file.size)}</td>
                <td className="text-sm">{f.error ?? done?.error ?? (done ? 'Uploaded' : 'Ready')}</td>
              </tr>
            );
          })}
        </Table>
      )}
      {versions.length > 1 && (
        <p className="mt-3 text-sm text-ink-2">These files name {versions.length} different versions ({versions.join(', ')}); each is uploaded to its own.</p>
      )}
      <Diagnostics error={files.find((f) => f.error)?.error ?? results?.find((r) => r.error)?.error} />
    </Dialog>
  );
}
