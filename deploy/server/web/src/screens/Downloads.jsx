// SPDX-License-Identifier: Apache-2.0
//
// Downloads (ADR 0041): the agent packages the server holds (GET /api/agent-packages) with their
// platform, version, size and SHA-256, and the install commands with this server's address filled
// in. Downloads are plain links to the unauthenticated /download/ route.
import { api } from '../lib/api.js';
import { installCommands, kind, platform, sizeText } from '../lib/downloads.js';
import { usePoll } from '../hooks.js';
import { CopyButton } from '../ui/Copy.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { H3, Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';

const CODE = 'mb-3 overflow-x-auto rounded-ctl bg-tint px-3.5 py-[11px] font-mono text-sm whitespace-pre';

export default function Downloads() {
  const list = usePoll(() => api('/api/agent-packages'), 60000);
  const cmds = installCommands(list.data?.serverUrl || location.origin);
  return (
    <>
      <PageHeader title="Downloads" description="Agent packages this server offers. Install one on a machine to run jobs on it." />
      <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="The server has no agent packages. Put the build-agents.sh output in its agents folder (see docs/agents.md).">
        {(d) => (
          <Table label="Agent packages" head={['Package', 'Platform', 'Version', { label: 'Size', num: true }, 'SHA-256', '']}>
            {d.items.map((p) => (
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
                    <CopyButton text={p.sha256} label={`Copy SHA-256 of ${p.name}`} />
                  </div>
                </td>
                <td className="w-px text-right">
                  <a className="button" href={'/download/' + p.name} download aria-label={`Download ${p.name}`}>
                    Download
                  </a>
                </td>
              </tr>
            ))}
          </Table>
        )}
      </Panel>
      <section className="mt-8 max-w-[96ch]" aria-labelledby="quick-install">
        <h2 id="quick-install" className={H3}>
          Quick install
        </h2>
        <p className="mb-3 text-ink-2">
          Replace &lt;TOKEN&gt; with a registration token from <a href="/admin/regtokens">Tokens</a> and &lt;POOL&gt; with the pool it allows. The script
          downloads the agent from this server and checks its SHA-256.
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
      </section>
    </>
  );
}
