// SPDX-License-Identifier: Apache-2.0
//
// Glyph: the house icon set of docs/web-ui.md section 19, 16px outline at a 1.5px stroke with
// round ends, drawn in the line-diagram language (stations as circles, straight track between).
// Drawn inline: no image request, no icon library (plan R5). Decorative: give the control that
// holds it a visible label or an aria-label. Status lamps stay in Icon.jsx.
// Props: name (a key of GLYPHS).

const GLYPHS = {
  // the product mark: a hollow station, the track, a lit lamp
  mark: (
    <>
      <circle cx="3.25" cy="8" r="2" />
      <path d="M5.25 8h5.5" />
      <circle cx="12.75" cy="8" r="2.25" className="fill" />
    </>
  ),
  dashboard: <path d="M2.75 2.75h4.5v5.5h-4.5zM8.75 2.75h4.5v3h-4.5zM8.75 7.25h4.5v6h-4.5zM2.75 9.75h4.5v3.5h-4.5z" />,
  pipelines: (
    <>
      <circle cx="3.5" cy="4.5" r="1.75" />
      <circle cx="12.5" cy="11.5" r="1.75" />
      <path d="M5.25 4.5h2.25a1.5 1.5 0 0 1 1.5 1.5v4a1.5 1.5 0 0 0 1.5 1.5h.25" />
    </>
  ),
  environments: <path d="M2.25 13.25h11.5M3.75 13.25V6.5L8 3l4.25 3.5v6.75M6.5 13.25v-3.5h3v3.5" />,
  agents: (
    <>
      <path d="M2.75 3h10.5v4h-10.5zM2.75 9h10.5v4h-10.5z" />
      <path d="M5 5h.01M5 11h.01" className="dot" />
    </>
  ),
  tokens: (
    <>
      <circle cx="5" cy="8" r="2.75" />
      <path d="M7.75 8h5.5M11 8v2.25M13.25 8v1.75" />
    </>
  ),
  robots: (
    <>
      <path d="M3.25 5.75h9.5v7h-9.5zM8 5.75V3.25M1.25 8.5v2M14.75 8.5v2M6.5 10.75h3" />
      <path d="M6 8.25h.01M10 8.25h.01" className="dot" />
    </>
  ),
  connections: <path d="M6.75 9.25l2.5-2.5M7.75 4.75l1-1a2.5 2.5 0 0 1 3.5 3.5l-1 1M8.25 11.25l-1 1a2.5 2.5 0 0 1-3.5-3.5l1-1" />,
  library: <path d="M2.75 2.75h3v10.5h-3zM5.75 2.75h3v10.5h-3zM9.25 3.6l2.9-.75 2.6 10.15-2.9.75z" />,
  users: (
    <>
      <circle cx="6" cy="5.5" r="2.25" />
      <path d="M1.75 13c.5-2.25 2.25-3.5 4.25-3.5s3.75 1.25 4.25 3.5M10.75 3.4a2.25 2.25 0 0 1 0 4.2M12 9.75c1.25.5 2 1.6 2.25 3.25" />
    </>
  ),
  roles: <path d="M8 2.25l4.75 1.75v4c0 3-2 4.75-4.75 5.75C5.25 12.75 3.25 11 3.25 8V4zM6 8l1.5 1.5L10.25 6.75" />,
  projects: <path d="M8 2.5l5.5 2.75L8 8 2.5 5.25zM2.5 8L8 10.75 13.5 8M2.5 10.75L8 13.5l5.5-2.75" />,
  audit: <path d="M3.75 2.75h8.5v10.5h-8.5zM6 5.75h4M6 8h4M6 10.25h2.25" />,
  tasks: <path d="M10.25 2.75a2.75 2.75 0 0 0-2.5 3.9L2.9 11.5a1.2 1.2 0 0 0 1.6 1.6l4.85-4.85a2.75 2.75 0 0 0 3.9-2.5l-1.75 1.5-1.75-.5-.5-1.75z" />,
  guide: <path d="M8 4.25C6.5 3.25 4.5 3 2.75 3.25v9c1.75-.25 3.75 0 5.25 1 1.5-1 3.5-1.25 5.25-1v-9C11.5 3 9.5 3.25 8 4.25zM8 4.25v9" />,
  account: (
    <>
      <circle cx="8" cy="8" r="5.75" />
      <circle cx="8" cy="6.75" r="2" />
      <path d="M4.5 12.25c.75-1.5 2-2.25 3.5-2.25s2.75.75 3.5 2.25" />
    </>
  ),
  signout: <path d="M6.25 2.75h-3.5v10.5h3.5M9.75 5l3 3-3 3M12.75 8h-7" />,
  search: (
    <>
      <circle cx="7" cy="7" r="4.25" />
      <path d="M10.25 10.25l3 3" />
    </>
  ),
  more: <path d="M8 3.5h.01M8 8h.01M8 12.5h.01" className="dot" />,
  close: <path d="M4 4l8 8M12 4l-8 8" />,
  menu: <path d="M2.75 4.25h10.5M2.75 8h10.5M2.75 11.75h10.5" />,
  chevron: <path d="M4.5 6.25L8 9.75l3.5-3.5" />,
  check: <path d="M3.5 8.25l3 3 6-6.5" />,
  plus: <path d="M8 3v10M3 8h10" />,
  folder: <path d="M2.75 4.25h3.75l1.5 1.5h5.25v7.25H2.75z" />,
};

export function Glyph({ name }) {
  return (
    <svg className="glyph" viewBox="0 0 16 16" width="16" height="16" aria-hidden="true" focusable="false">
      {GLYPHS[name]}
    </svg>
  );
}
