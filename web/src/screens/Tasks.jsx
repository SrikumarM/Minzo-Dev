// SPDX-License-Identifier: Apache-2.0
//
// Tasks (docs/web-ui.md section 13): the installed tasks and each one's inputs. No import button:
// importing stays a CLI command.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { usePoll } from '../hooks.js';
import { Dialog } from '../ui/Dialog.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';

const dash = <span className="muted">-</span>;

export default function Tasks() {
  const list = usePoll(() => api('/api/tasks'), 15000);
  const [open, setOpen] = useState(null);
  return (
    <>
      <h1>Tasks</h1>
      <div className="sheet">
        <Panel poll={list} empty={(d) => d.items.length === 0} emptyText="No tasks are installed.">
          {(d) => (
            <Table label="Tasks" head={['Name', 'Versions', 'Source']}>
              {d.items.map((t) => (
                <tr key={t.name}>
                  <td>
                    <button type="button" className="text" onClick={() => setOpen(t)}>
                      {t.name}
                    </button>
                  </td>
                  <td>{t.versions.join(', ')}</td>
                  <td>{t.builtIn ? 'Built-in' : 'Plugin'}</td>
                </tr>
              ))}
            </Table>
          )}
        </Panel>
      </div>
      {open && (
        <Dialog title={`${open.name}@${open.versions[0]?.split('.')[0] ?? ''}`} onClose={() => setOpen(null)}>
          <p className="muted">
            {open.builtIn ? 'Built-in' : 'Plugin'}, version {open.versions.join(', ')}.
          </p>
          <h3>Inputs</h3>
          {open.inputs.length === 0 ? (
            <p className="muted">This task takes no inputs.</p>
          ) : (
            <Table label={`Inputs of ${open.name}`} head={['Name', 'Type', 'Required', 'Default', 'Options']}>
              {open.inputs.map((i) => (
                <tr key={i.name}>
                  <td>{i.name}</td>
                  <td>{i.type}</td>
                  <td>{i.required ? 'Yes' : 'No'}</td>
                  <td className="wrap">{i.default || dash}</td>
                  <td className="wrap">{i.options?.length ? i.options.join(', ') : dash}</td>
                </tr>
              ))}
            </Table>
          )}
        </Dialog>
      )}
    </>
  );
}
