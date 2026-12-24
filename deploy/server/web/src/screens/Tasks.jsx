// SPDX-License-Identifier: Apache-2.0
//
// Tasks: the imported plugin tasks, the highest version of each major, from GET /api/tasks (ADR
// 0029), with an Import task button for tasks.import. The built-in tasks are in the Guide.
// shortcut: a plugin task has no Guide page with its inputs, render one from the stored manifest when plugin tasks are in wide use (TD-220)
import { useState } from 'react';
import { api } from '../lib/api.js';
import { startUploads } from '../lib/uploads.js';
import { usePoll } from '../hooks.js';
import { bytes } from '../lib/run.js';
import { Dialog } from '../ui/Dialog.jsx';
import { DropZone } from '../ui/DropZone.jsx';
import { Empty } from '../ui/Empty.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Pager } from '../ui/Pager.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import { useFinished } from '../ui/UploadCard.jsx';

const plugins = (d) => (d?.items ?? []).filter((t) => t.plugin);
const matches = (t, q) => [t.name, t.friendlyName, t.category, t.description].some((s) => (s ?? '').toLowerCase().includes(q));
const counted = (n) => `${n} task${n === 1 ? '' : 's'}`;

export default function Tasks({ session }) {
  const list = usePoll(() => api('/api/tasks'));
  const [search, setSearch] = useState('');
  const [importing, setImporting] = useState(false);
  useFinished('task', list.reload);
  const mayImport = session.can('tasks.import');
  const q = search.trim().toLowerCase();
  const rows = plugins(list.data).filter((t) => matches(t, q));
  return (
    <>
      <PageHeader
        title="Tasks"
        description={
          <>
            Tasks imported from bundles. Built-in tasks are in the{' '}
            <a className="font-semibold text-live" href="/guide">
              Guide
            </a>
            .
          </>
        }
        actions={
          mayImport && (
            <button type="button" className="primary" onClick={() => setImporting(true)}>
              Import task
            </button>
          )
        }
      />
      <Toolbar searchLabel="Search tasks" search={search} onSearch={setSearch} count={list.data && counted(rows.length)} />
      <Panel
        poll={list}
        shape="table"
        empty={(d) => plugins(d).length === 0}
        emptyText={mayImport ? 'No task is imported yet. Import a bundle zip with task.yaml at its root.' : 'No task is imported yet.'}
      >
        {() =>
          rows.length === 0 ? (
            <Empty>No task matches this search.</Empty>
          ) : (
            <Pager items={rows} pkey="tasks">
              {(page) => (
                <Table label="Imported tasks" head={['Task', 'Category', 'Purpose', { label: 'Version', num: true }]}>
                  {page.map((t) => (
                    <tr key={`${t.name}@${t.version}`}>
                      <td>
                        <span className="font-semibold whitespace-nowrap">{`${t.name}@${t.version.split('.')[0]}`}</span>
                        <span className="block text-sm text-ink-2">{t.friendlyName}</span>
                      </td>
                      <td className="text-ink-2">{t.category}</td>
                      <td>{t.description}</td>
                      <td className="num">{t.version}</td>
                    </tr>
                  ))}
                </Table>
              )}
            </Pager>
          )
        }
      </Panel>
      {importing && <ImportTask onClose={() => setImporting(false)} />}
    </>
  );
}

// ImportTask hands each bundle zip to the upload card in the corner (lib/uploads.js) and closes.
// MAX_BUNDLE is the server's bundle limit (tasks.MaxBundleZip); a file over it, or not a .zip, is
// flagged here and keeps Import task off.
const MAX_BUNDLE = 100 << 20;
const problem = (f) => (!/\.zip$/i.test(f.name) ? 'not a .zip file' : f.size > MAX_BUNDLE ? 'more than 100 MiB' : '');

// ImportTask takes zips by drop or Browse, as the secure file and agent version uploads do.
function ImportTask({ onClose }) {
  const [files, setFiles] = useState([]);
  const bad = files.some(problem);
  const submit = () => {
    startUploads(files.map((file) => ({ kind: 'task', name: file.name, size: file.size, url: '/api/tasks/import', type: 'application/zip', file })));
    onClose();
  };
  return (
    <Dialog title="Import task" onClose={onClose} onSubmit={submit} submitLabel="Import task" submitDisabled={!files.length || bad}>
      <DropZone text="Drag and drop task bundles here or click Browse to select them." multiple onFiles={(l) => setFiles([...l])} />
      {files.map((f) => (
        <p key={f.name} className={`mb-1 ${problem(f) ? 'text-bad' : 'text-ink-2'}`}>
          {f.name}, {bytes(f.size)}
          {problem(f) && `: ${problem(f)}`}
        </p>
      ))}
      <p className="mt-3 text-ink-2">Each zip has task.yaml at its root and is at most 100 MiB. A version imported once cannot be imported again.</p>
    </Dialog>
  );
}
