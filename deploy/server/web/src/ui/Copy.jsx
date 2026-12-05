// SPDX-License-Identifier: Apache-2.0
//
// CopyButton copies text and says "Copied" beside it. Props: text, label (accessible name when
// "Copy" alone is unclear), primary, icon (a compact copy-glyph button instead of the "Copy" word,
// for a dense place such as a table cell), row (a square icon button matching IconButton, for a
// table's row-action column: it flips to a check for a moment instead of growing the cell with text).
// ShownOnce: a dialog that shows a new secret (registration token, one-time password) with Copy.
// The value lives only in the caller's dialog state and is gone when the dialog closes.
// Props: title, message, label (of the value field), value, onClose.
import { useRef, useState } from 'react';
import { Dialog } from './Dialog.jsx';
import { Field } from './Field.jsx';
import { Glyph } from './Glyph.jsx';
import { Tip } from './Tip.jsx';

export function CopyButton({ text, label, primary = false, icon = false, row = false }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef(null);
  const copy = async (e) => {
    const at = e.currentTarget.parentNode;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // No clipboard API (plain http): copy through a selection inside the same dialog, if any.
      const t = document.createElement('textarea');
      t.value = text;
      at.append(t);
      t.select();
      document.execCommand('copy');
      t.remove();
    }
    setCopied(true);
  };
  if (row) {
    // Reset the check after a moment so the button is ready to copy again; the ref clears any
    // pending reset first so quick repeats do not flip it back early.
    const flip = (e) => {
      copy(e);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1200);
    };
    return (
      <Tip label={copied ? 'Copied' : label}>
        <button type="button" className={`icon h-8 min-h-8 w-8${copied ? ' text-ok' : ''}`} aria-label={label} onClick={flip}>
          <Glyph name={copied ? 'check' : 'clone'} />
        </button>
      </Tip>
    );
  }
  if (icon) {
    return (
      <span className="inline-flex items-center gap-1.5">
        <button type="button" className="text" aria-label={label} onClick={copy}>
          <Glyph name="clone" size={15} />
        </button>
        <span role="status" className="text-sm text-ink-2">{copied ? 'Copied' : ''}</span>
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-2">
      <button type="button" className={primary ? 'primary' : undefined} aria-label={label} onClick={copy}>
        Copy
      </button>
      <span role="status" className="text-sm text-ink-2">{copied ? 'Copied' : ''}</span>
    </span>
  );
}

export function ShownOnce({ title, message, label, value, onClose }) {
  return (
    <Dialog title={title} onClose={onClose}>
      <p>{message}</p>
      <Field label={label}>
        <input readOnly value={value} onFocus={(e) => e.target.select()} />
      </Field>
      <p>
        <CopyButton text={value} primary />
      </p>
    </Dialog>
  );
}
