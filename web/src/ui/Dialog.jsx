// SPDX-License-Identifier: Apache-2.0
//
// Dialog: a modal form, centred; keep it for confirmations that name their object (R6).
// SideSheet: the same modal form as a sheet from the right, full screen below 640px, with a Close
// button in its title row; every create and edit form uses it (R6).
// Render either only while open. It takes focus on its first field, traps Tab and Shift+Tab,
// closes on Escape (not while busy, so an answer such as a new token's value is not lost), and
// returns focus to the control that opened it.
// Props: title, onClose, onSubmit (leave out for a dialog with only Close), submitLabel,
// busy (disables submit while its call runs), error (shown beside the buttons), danger (red submit),
// children (the fields).
import { useEffect, useId, useRef } from 'react';
import { Diagnostics } from './Diagnostics.jsx';
import { Glyph } from './Glyph.jsx';

const FOCUSABLE = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled)';

export const SideSheet = (props) => <Dialog {...props} side />;

export function Dialog({ title, onClose, onSubmit, submitLabel, busy = false, error, danger = false, side = false, children }) {
  const ref = useRef(null);
  const id = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  useEffect(() => {
    const opener = document.activeElement;
    const d = ref.current;
    d.showModal();
    d.querySelector('.dialog-body').querySelector(FOCUSABLE)?.focus();
    return () => {
      if (d.open) d.close();
      // the opener may be gone (a decided approval's row), so focus falls back to the main region
      if (opener?.isConnected) opener.focus();
      else document.querySelector('main')?.focus();
    };
  }, []);

  const trap = (e) => {
    if (e.key !== 'Tab') return;
    const all = [...ref.current.querySelectorAll(FOCUSABLE)];
    const edge = e.shiftKey ? all[0] : all.at(-1);
    if (document.activeElement === edge) {
      e.preventDefault();
      (e.shiftKey ? all.at(-1) : all[0]).focus();
    }
  };

  return (
    <dialog
      ref={ref}
      className={side ? 'dialog side' : 'dialog'}
      aria-labelledby={id}
      onKeyDown={trap}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClose={() => closeRef.current()}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (onSubmit && !busy) onSubmit();
        }}
      >
        <header className="dialog-head">
          <h2 id={id}>{title}</h2>
          {side && (
            <button type="button" className="icon" aria-label="Close" onClick={onClose} disabled={busy}>
              <Glyph name="close" />
            </button>
          )}
        </header>
        <div className="dialog-body">
          {children}
          <Diagnostics error={error} />
        </div>
        <div className="actions">
          {onSubmit && (
            <button type="submit" className={danger ? 'danger' : 'primary'} disabled={busy}>
              {submitLabel}
            </button>
          )}
          <button type="button" onClick={onClose} disabled={busy}>
            {onSubmit ? 'Cancel' : 'Close'}
          </button>
        </div>
      </form>
    </dialog>
  );
}
