// SPDX-License-Identifier: Apache-2.0
//
// StageStrip: a run's stages as lamps in stage order (R67), joined by short dashes, each named for
// screen readers and on hover. Props: run (a run item of GET /api/runs with stages).
import { named } from '../lib/run.js';
import { statusOf } from '../lib/status.js';
import { Icon } from './Icon.jsx';

export function StageStrip({ run }) {
  return (
    <ol className="flex flex-wrap items-center gap-y-1" aria-label={`Stages of ${run.buildNumber}`}>
      {run.stages.map((s, i) => {
        const { label, lamp } = statusOf(s);
        const text = `${named(s.name)}: ${label}`;
        return (
          <li key={s.name} title={text} className="flex items-center">
            {i > 0 && <span aria-hidden="true" className="mx-0.5 h-0.5 w-1.5 bg-edge" />}
            <Icon name={lamp} size={18} />
            <span className="sr-only">{text}</span>
          </li>
        );
      })}
    </ol>
  );
}
