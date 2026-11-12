// SPDX-License-Identifier: Apache-2.0
//
// IconButton: a row action drawn as a glyph, with its name as aria-label and as a tooltip (Tip).
// Row actions in the admin tables use it instead of a text button or an overflow menu item.
// Props: icon (a Glyph name), label (the accessible name and the tip), onClick, danger, disabled.
import { Glyph } from './Glyph.jsx';
import { Tip } from './Tip.jsx';

export function IconButton({ icon, label, onClick, danger = false, disabled = false }) {
  return (
    <Tip label={label}>
      <button type="button" className={`icon h-8 min-h-8 w-8${danger ? ' text-bad' : ''}`} aria-label={label} disabled={disabled} onClick={onClick}>
        <Glyph name={icon} />
      </button>
    </Tip>
  );
}
