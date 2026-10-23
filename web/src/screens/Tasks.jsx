// SPDX-License-Identifier: Apache-2.0
//
// Tasks (docs/web-ui.md section 13, plan R53): the installed tasks, each linked to its Guide page,
// which holds its inputs and examples. No import button: importing stays a CLI command.
import { useState } from 'react';
import { api } from '../lib/api.js';
import { usePoll } from '../hooks.js';
import { Chip } from '../ui/Chip.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';
import { Panel } from '../ui/Panel.jsx';
import { Table } from '../ui/Table.jsx';
import { Toolbar } from '../ui/Toolbar.jsx';
import './guide.css';

export default function Tasks() {
  const list = usePoll(() => api('/api/tasks'), 15000);
  const [text, setText] = useState('');
  return (
    <>
      <PageHeader title="Tasks" description="The tasks this server runs. Each one's inputs and examples are on its Guide page." />
      <Panel poll={list} className="flush" empty={(d) => d.items.length === 0} emptyText="No tasks are installed.">
        {(d) => {
          const shown = d.items.filter((t) => t.name.toLowerCase().includes(text.trim().toLowerCase()));
          return (
            <>
              <Toolbar searchLabel="Search tasks" search={text} onSearch={setText} count={`${shown.length} of ${d.items.length} tasks`} />
              <div className="task-register">
                <Table label="Tasks" head={['Name', 'Versions', 'Source', 'Availability']}>
                  {shown.map((t) => (
                    <tr key={t.name}>
                      <td>
                        <a href={'/guide/' + encodeURIComponent(t.name)}>{t.name}</a>
                      </td>
                      <td>{t.versions.join(', ')}</td>
                      <td>{t.builtIn ? 'Built-in' : 'Plugin'}</td>
                      {/* An installed task has its manifest here, so it is available (R51). */}
                      <td>
                        <Chip lamp="succeeded">Available</Chip>
                      </td>
                    </tr>
                  ))}
                </Table>
              </div>
            </>
          );
        }}
      </Panel>
    </>
  );
}
