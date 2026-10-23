// SPDX-License-Identifier: Apache-2.0
//
// Dialog: a modal form, centred; keep it for confirmations that name their object.
// SideSheet: the same modal form as a sheet from the right, full screen below 640px, with a Close
// button in its title row, a body that scrolls and a footer that stays; every create and edit
// form uses it. Each fades in as the person opens it (off under reduced motion).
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

const FRAME = 'max-h-none max-w-none overflow-hidden bg-panel p-0 text-ink shadow-float transition-[opacity,translate] duration-[160ms] ease-out starting:opacity-0';
const CENTRED = 'm-auto w-[min(520px,calc(100vw-32px))] rounded-panel starting:translate-y-2';
const SIDE = 'my-0 mr-0 ml-auto h-dvh w-full border-l border-rule sm:w-[480px] starting:translate-x-4';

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
    d.querySelector('[data-body]').querySelector(FOCUSABLE)?.focus();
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
      className={`${FRAME} ${side ? SIDE : CENTRED}`}
      aria-labelledby={id}
      onKeyDown={trap}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClose={() => closeRef.current()}
    >
      <form
        className={side ? 'flex h-full flex-col' : 'flex max-h-[calc(100dvh-32px)] flex-col'}
        onSubmit={(e) => {
          e.preventDefault();
          if (onSubmit && !busy) onSubmit();
        }}
      >
        <header className={`flex items-center justify-between gap-3 px-[22px] pt-5 ${side ? 'border-b border-rule pb-4' : ''}`}>
          <h2 id={id} className="text-xl font-extrabold font-stretch-[112%]">
            {title}
          </h2>
          {side && (
            <button type="button" className="icon -mr-2" aria-label="Close" onClick={onClose} disabled={busy}>
              <Glyph name="close" />
            </button>
          )}
        </header>
        <div data-body className="min-h-0 flex-1 overflow-y-auto px-[22px] py-4 [&>p]:mb-3 [&>p]:max-w-[64ch]">
          {children}
          <Diagnostics error={error} />
        </div>
        <div className={`flex flex-wrap gap-2 px-[22px] pb-5 ${side ? 'border-t border-rule pt-4' : ''}`}>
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
