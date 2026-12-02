// SPDX-License-Identifier: Apache-2.0
//
// Step 1, Connect: the project's git connections. A row picks one; one link above the list opens
// the Connections screen, which is where a connection of any kind is added.
import { describe } from '../../lib/wizard.js';
import { projectPath } from '../../lib/router.js';
import { Empty } from '../../ui/Empty.jsx';
import { BranchGlyph, LIST, ROW_BUTTON, ROW_RULE } from './parts.jsx';

export default function Connect({ project, conns, kinds, mayAdd, onPick }) {
  // One way in, used above the list and by the empty state, rather than a menu of kinds per row:
  // the Connections screen owns every kind's form. It is sent no kind and no return address,
  // because that screen reads neither; coming back to the wizard afterwards is work of its own.
  const add = mayAdd && (
    <a className="font-semibold" href={projectPath(project, '/connections')}>
      Add new connection
    </a>
  );

  if (conns.length === 0) {
    return (
      <div className={LIST}>
        <Empty action={add}>
          No git connection in {project} yet. {mayAdd ? 'Add one so the pipeline can read your repository.' : 'Ask an admin to add one.'}
        </Empty>
      </div>
    );
  }
  return (
    <>
      {add && <div className="mb-2 flex justify-end text-sm">{add}</div>}
      <ul className={LIST} aria-label="Git connections">
        {conns.map((c) => (
          <li key={c.id} className={ROW_RULE}>
            <button type="button" className={ROW_BUTTON} onClick={() => onPick(c)}>
              <BranchGlyph />
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2">
                  <span className="truncate text-lg">{c.name}</span>
                  <span className="rounded-chip bg-tint px-2 py-px text-xs font-semibold text-ink-2">YAML</span>
                </span>
                <span className="block truncate text-ink-2">{describe(c, kinds)}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}
