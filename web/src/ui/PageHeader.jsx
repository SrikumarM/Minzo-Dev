// SPDX-License-Identifier: Apache-2.0
//
// PageHeader: the screen's one h1, set heavy and wide, an optional line about its data, and its
// actions at the right; the primary one is a button with className="primary". On a project page
// the project's name stands above the title as a link to its Dashboard (R16).
// Props: title, description (node), actions (node), project (the project to name where the address
// has none, as on a run page). H1 is the h1's class string, for the screens that set their own
// header (the run page); ProjectLink is the name above the title, for the same screens.
import { projectPath } from '../lib/router.js';
import { useRoute } from '../hooks.js';

export const H1 = 'text-display font-extrabold tracking-[-0.015em] font-stretch-[116%]';

export function ProjectLink({ project }) {
  return (
    <a className="mb-1 inline-block max-w-full truncate text-sm font-semibold text-ink-2 no-underline hover:text-ink hover:underline" href={projectPath(project)}>
      {project}
    </a>
  );
}

export function PageHeader({ title, description, actions, project }) {
  const route = useRoute();
  const named = project ?? route.params.project;
  return (
    <header className="mb-[26px] flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0 flex-[1_1_420px]">
        {named && <ProjectLink project={named} />}
        <h1 className={H1}>{title}</h1>
        {description && <p className="mt-1.5 max-w-[64ch] text-ink-2">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </header>
  );
}
