// SPDX-License-Identifier: Apache-2.0
//
// PageHeader: the screen's one h1, set heavy and wide, an optional line about its data, and its
// actions at the right; the primary one is a button with className="primary". The project's name
// above the title of a project screen is the shell's context bar (ui/ProjectSwitch.jsx).
// Props: title, description (node), actions (node), back (node: a Back button left of the title). H1 is the h1's class string, for the screens
// that set their own header (the run page); ProjectLink is the context bar, for the run page, whose
// project is not in its address.
export { ProjectSwitch as ProjectLink } from './ProjectSwitch.jsx';

export const H1 = 'text-display font-extrabold tracking-[-0.015em] font-stretch-[116%]';

export function PageHeader({ title, description, actions, back }) {
  return (
    <header className="mb-[26px] flex flex-wrap items-end justify-between gap-4">
      <div className="flex min-w-0 flex-[1_1_420px] items-start gap-3">
        {back}
        <div className="min-w-0">
          <h1 className={H1}>{title}</h1>
          {description && <p className="mt-1.5 max-w-[64ch] text-ink-2">{description}</p>}
        </div>
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </header>
  );
}
