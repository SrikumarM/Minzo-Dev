// SPDX-License-Identifier: Apache-2.0
//
// ProjectSwitch: the context bar above the title of a project screen (M14e). A button names the
// current project; it opens a Popover (ADR 0025) of the caller's projects, the current one ticked, a
// filter when there are more than MAX_PROJECTS, and "All projects" for a caller who may view
// projects. Choosing a project keeps the screen (lib/router.js switchPath); the entries are links,
// so the shell's click handler navigates and closes the panel. Arrow keys move between the filter
// and the links, Enter in the filter opens the first match, Escape returns to the button. With one
// project and no "All projects" the name is plain text. "All projects" opens /overview, the Dashboard of every project; there project is null. Props: project (the current project, or null).
import { useId, useRef, useState } from 'react';
import { MAX_PROJECTS, switchList } from '../lib/nav.js';
import { switchPath } from '../lib/router.js';
import { navigate, useRoute, useSession } from '../hooks.js';
import { Glyph } from './Glyph.jsx';
import { Popover } from './Popover.jsx';

const NAME = 'inline-flex min-h-8 max-w-full items-center gap-1.5 text-sm font-semibold text-ink-2 whitespace-nowrap';
const ITEM = 'flex min-h-8 items-center justify-between gap-2 rounded-chip px-2.5 py-1 text-ink no-underline hover:bg-tint aria-[current=true]:font-bold max-sm:min-h-11';

export function ProjectSwitch({ project }) {
  const { projects, can } = useSession();
  const route = useRoute();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const button = useRef(null);
  const id = useId();
  const { items, more } = switchList(projects, project, query);
  const all = projects.length > 1 || can('projects.view'); // "All projects" opens the overview of every project
  const href = (p) => switchPath(route.path, p);

  const close = (why) => {
    setOpen(false);
    setQuery('');
    if (why === 'escape') button.current.focus();
  };
  const arrows = (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const stops = [...e.currentTarget.querySelectorAll('input, a[href]')];
    stops[Math.max(0, Math.min(stops.length - 1, stops.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1)))]?.focus();
  };

  if (projects.length < 2 && !all) {
    return (
      <div className="mb-2 flex">
        <span className={NAME}>
          <Glyph name="projects" />
          <span>{project ?? 'All projects'}</span>
        </span>
      </div>
    );
  }
  return (
    <div className="mb-2 flex">
      <button
        ref={button}
        type="button"
        aria-label={`Project: ${project ?? 'all projects'}`}
        aria-haspopup="true"
        aria-expanded={open}
        aria-controls={id}
        className={`${NAME} -ml-2 border-transparent px-2 hover:border-transparent hover:text-ink`}
        onClick={() => setOpen(!open)}
      >
        <Glyph name="projects" />
        <span>{project ?? 'All projects'}</span>
        <Glyph name="chevron" size={14} />
      </button>
      <Popover
        id={id}
        open={open}
        anchor={button}
        onClose={close}
        limit={400}
        className="w-auto min-w-[240px] max-w-[calc(calc(100vw/var(--zoom))-32px)] p-1"
        onKeyDown={arrows}
        onOpen={(p) => (p.querySelector('input') ?? p.querySelector('a[aria-current]') ?? p.querySelector('a[href]'))?.focus()}
      >
        {projects.length > MAX_PROJECTS && (
          <input
            aria-label="Filter projects"
            placeholder="Filter projects"
            autoComplete="off"
            className="mb-1"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && items[0] && navigate(href(items[0]))}
          />
        )}
        <ul aria-label="Projects">
          {items.map((p) => (
            <li key={p}>
              <a href={href(p)} aria-current={p === project ? 'true' : undefined} className={ITEM}>
                <span className="whitespace-nowrap">{p}</span>
                {p === project && <Glyph name="check" />}
              </a>
            </li>
          ))}
        </ul>
        {items.length === 0 && <p className="px-2.5 py-1.5 text-ink-2">No project matches.</p>}
        {more > 0 && <p className="px-2.5 py-1.5 text-sm text-ink-2">{more} more, type to filter</p>}
        {all && (
          <div className="mt-1 border-t border-rule pt-1">
            <a href="/overview" aria-current={project == null ? 'true' : undefined} className={ITEM}>
              All projects
              {project == null && <Glyph name="check" />}
            </a>
          </div>
        )}
      </Popover>
    </div>
  );
}
