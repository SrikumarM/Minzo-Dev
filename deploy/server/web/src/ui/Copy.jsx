// SPDX-License-Identifier: Apache-2.0
//
// CopyButton copies text and says "Copied" beside it. Props: text, label (accessible name when
// "Copy" alone is unclear), primary, icon (a compact copy-glyph button instead of the "Copy" word,
// for a dense place such as a table cell).
// ShownOnce: a dialog that shows a new secret (registration token, one-time password) with Copy.
// The value lives only in the caller's dialog state and is gone when the dialog closes.
// Props: title, message, label (of the value field), value, onClose.
import { useState } from 'react';
import { Dialog } from './Dialog.jsx';
import { Field } from './Field.jsx';
import { Glyph } from './Glyph.jsx';

export function CopyButton({ text, label, primary = false, icon = false }) {
  const [copied, setCopied] = useState(false);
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
