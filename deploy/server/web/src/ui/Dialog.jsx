// SPDX-License-Identifier: Apache-2.0
//
// Dialog: the only modal (ADR 0025 "Overlay layer"). It opens centred over the scrim, in one of
// three widths by purpose: sm (440px) for a confirmation, md (560px) for a form, lg (720px) for the
// roles matrix and the variable group editor. It has a header (with a Close button on a form; a
// dialog with only Close keeps that button in its footer), a body that scrolls and a footer that stays. Below 640px a form (md, lg) fills the screen while a
// confirmation (sm) stays a centred card. It fades in with a small rise (off under reduced motion).
// Render it only while open. It takes focus on its first field, traps Tab and Shift+Tab, closes on
// Escape (not while busy, so an answer such as a new token's value is not lost), and returns focus to
// the control that opened it. A list open inside it takes the first Escape (Select.jsx, useDismiss).
// Props: title, size ('sm', 'md' default or 'lg'), onClose, onSubmit (leave out for a dialog with
// only Close), submitLabel, busy (disables submit while its call runs), submitDisabled (disables
// submit alone, while the form cannot be sent yet), error (shown beside the
// buttons), danger (red submit), children (the fields).
import { useEffect, useId, useRef } from 'react';
import { Diagnostics } from './Diagnostics.jsx';
import { Glyph } from './Glyph.jsx';

const FOCUSABLE = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled)';

const FRAME = 'm-auto max-h-none max-w-none overflow-hidden bg-panel p-0 text-ink shadow-float transition-[opacity,translate] duration-[160ms] ease-out starting:translate-y-1 starting:opacity-0';
const SIZES = {
  sm: 'w-[min(440px,calc(100vw-32px))] rounded-panel',
  md: 'w-[min(560px,calc(100vw-32px))] rounded-panel max-sm:h-dvh max-sm:max-h-dvh max-sm:w-screen max-sm:rounded-none',
  lg: 'w-[min(720px,calc(100vw-32px))] rounded-panel max-sm:h-dvh max-sm:max-h-dvh max-sm:w-screen max-sm:rounded-none',
};

export function Dialog({ title, onClose, onSubmit, submitLabel, busy = false, submitDisabled = false, error, danger = false, size = 'md', children }) {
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
      className={`${FRAME} ${SIZES[size]}`}
      aria-labelledby={id}
      onKeyDown={trap}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClose={() => closeRef.current()}
    >
      <form
        className={`flex max-h-[calc(100dvh-32px)] flex-col ${size === 'sm' ? '' : 'max-sm:h-full max-sm:max-h-none'}`}
        onSubmit={(e) => {
          e.preventDefault();
          if (onSubmit && !busy) onSubmit();
        }}
      >
        <header className="flex items-center justify-between gap-3 border-b border-rule px-[22px] pt-5 pb-3">
          <h2 id={id} className="text-xl font-extrabold font-stretch-[112%]">
            {title}
          </h2>
          {onSubmit && (
            <button type="button" className="icon -mr-2" aria-label="Close" onClick={onClose} disabled={busy}>
              <Glyph name="close" />
            </button>
          )}
        </header>
        <div data-body className="min-h-0 flex-1 overflow-y-auto px-[22px] py-3 [&>p]:mb-3 [&>p]:max-w-[64ch]">
          {children}
          <Diagnostics error={error} />
        </div>
        <div className="flex flex-wrap gap-2 border-t border-rule px-[22px] py-4">
          {onSubmit && (
            <button type="submit" className={danger ? 'danger' : 'primary'} disabled={busy || submitDisabled}>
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
