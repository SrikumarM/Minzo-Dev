// SPDX-License-Identifier: Apache-2.0
//
// PipeGlyph: the small line glyphs of the pipeline lists and run rows (star, filter, pin, commit,
// trigger kinds, date and timer), drawn like Glyph.jsx at 16px with a 1.5 stroke. Decorative: the
// control or text beside it names the thing. Props: name, size (px, default 16), filled (the star
// of a starred pipeline).
import { CalendarClock, Clock, GitCommitHorizontal, GitPullRequest, ListFilter, Pin, Star, Timer, UserRound, Zap } from 'lucide-react';

const GLYPHS = {
  star: Star,
  filter: ListFilter,
  pin: Pin,
  commit: GitCommitHorizontal,
  user: UserRound,
  clock: Clock,
  pr: GitPullRequest,
  zap: Zap,
  date: CalendarClock,
  timer: Timer,
};

export function PipeGlyph({ name, size = 16, filled = false }) {
  const Lucide = GLYPHS[name];
  return <Lucide size={size} strokeWidth={1.5} fill={filled ? 'currentColor' : 'none'} aria-hidden="true" focusable="false" className="shrink-0" />;
}
