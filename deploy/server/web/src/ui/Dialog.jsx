// SPDX-License-Identifier: Apache-2.0
//
// Dialog: the only modal (ADR 0025 "Overlay layer"). It opens centred over the scrim, in one of
// widths by purpose: sm (440px) for a confirmation, md (560px) for a form, lg (720px) for the
// roles matrix and the variable group editor, full for My account, which opens maximized. It has a
// header with a Maximize (or Normal size) icon and a Close icon, a body that scrolls and, on a form, a
// footer that stays with the submit button and Cancel. Below 640px a form (md, lg) fills the screen
// while a confirmation (sm) stays a centred card. It fades in with a small rise (off under reduced motion).
// Render it only while open. It takes focus on its first field, traps Tab and Shift+Tab, closes on
// Escape (not while busy, so an answer such as a new token's value is not lost), and returns focus to
// the control that opened it. A list open inside it takes the first Escape (Select.jsx, useDismiss).
// Props: title, size ('sm', 'md' default or 'lg'), onClose, onSubmit (leave out for a dialog with
// only Close), submitLabel, busy (its call runs: submit is off and shows Dots), submitDisabled (disables
// submit alone, while the form cannot be sent yet), error (shown beside the
// buttons), danger (red submit), tools (icon buttons before Maximize), children (the fields). plain wraps the body in a div, not a form, for
// a container whose children carry their own forms (My account): a nested form tag is dropped by the
// parser, so its controls and submit would wrongly bind to the outer form. checking marks a dialog that
// another one replaces once the server has answered (DangerDelete.jsx CheckingDelete). An error that
// says the change was sent for approval takes the place of the fields and the buttons.
import { useEffect, useId, useRef, useState } from 'react';
import { Diagnostics } from './Diagnostics.jsx';
import { Dots } from './Dots.jsx';
import { Glyph } from './Glyph.jsx';
import { SentForApproval } from './SentForApproval.jsx';

const FOCUSABLE = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled)';

const FRAME = 'm-auto max-h-none max-w-none overflow-hidden bg-panel p-0 text-ink shadow-float';
const FADE = 'transition-[opacity,translate] duration-[160ms] ease-out starting:translate-y-1 starting:opacity-0';
// A form dialog (md, lg, full) carries a corner grip: drag it to resize. A confirmation (sm) is a
// fixed card, so a warning or error popup never changes size. Resizing is off below 640px, where a
// form fills the screen. The dialog still auto-sizes to its content until the grip is used.
const RESIZE = 'resize min-w-[340px] min-h-[220px] max-sm:resize-none max-sm:min-w-0 max-sm:min-h-0';
const SIZES = {
  sm: 'w-[min(440px,calc(calc(100vw/var(--zoom))-32px))] rounded-panel',
  md: `w-[min(560px,calc(calc(100vw/var(--zoom))-32px))] rounded-panel ${RESIZE} max-sm:h-[calc(100dvh/var(--zoom))] max-sm:max-h-[calc(100dvh/var(--zoom))] max-sm:w-[calc(100vw/var(--zoom))] max-sm:rounded-none`,
  lg: `w-[min(720px,calc(calc(100vw/var(--zoom))-32px))] rounded-panel ${RESIZE} max-sm:h-[calc(100dvh/var(--zoom))] max-sm:max-h-[calc(100dvh/var(--zoom))] max-sm:w-[calc(100vw/var(--zoom))] max-sm:rounded-none`,
  // full is the normal size of a page-sized popup (My account), which opens maximized.
  full: `w-[min(960px,calc(calc(100vw/var(--zoom))-32px))] rounded-panel ${RESIZE} max-sm:h-[calc(100dvh/var(--zoom))] max-sm:max-h-[calc(100dvh/var(--zoom))] max-sm:w-[calc(100vw/var(--zoom))] max-sm:rounded-none`,
};
// Maximized fills the viewport but for a 24px margin. It is important so that it wins over the size the
// grip wrote on the element, which is still there when the dialog goes back to its normal size.
const MAX = 'sm:h-[calc(calc(100dvh/var(--zoom))-48px)]! sm:w-[calc(calc(100vw/var(--zoom))-48px)]! resize-none!';

export function Dialog({ title, onClose, onSubmit, submitLabel, busy = false, submitDisabled = false, error, danger = false, size = 'md', plain = false, checking = false, tools, children }) {
  const ref = useRef(null);
  const closeButton = useRef(null);
  const [max, setMax] = useState(size === 'full');
  // This one takes the place of a checking dialog, still on screen as this renders: no second fade.
  const [swap] = useState(() => Boolean(document.querySelector('dialog[data-checking]')));
  const id = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const request = error?.request;
  useEffect(() => {
    if (request) closeButton.current.focus(); // the button that was pressed is gone
  }, [request]);

  useEffect(() => {
    const opener = document.activeElement;
    const d = ref.current;
    d.showModal();
    (d.querySelector('[data-body]').querySelector(FOCUSABLE) ?? closeButton.current).focus();
    return () => {
      if (d.open) d.close();
      // the opener may be gone (a decided approval's row), so focus falls back to the main region
      if (opener?.isConnected) opener.focus();
      else document.querySelector('main')?.focus();
    };
  }, []);

  const trap = (e) => {
    if (e.key !== 'Tab') return;
    const all = [...ref.current.querySelectorAll(FOCUSABLE)].filter((el) => el.getClientRects().length);
    const edge = e.shiftKey ? all[0] : all.at(-1);
    if (document.activeElement === edge) {
      e.preventDefault();
      (e.shiftKey ? all.at(-1) : all[0]).focus();
    }
  };

  // Non-sm forms fill the dialog box (h-full) so dragging the grip taller reveals body space, not a gap.
  const cls = `flex max-h-[calc(calc(100dvh/var(--zoom))-32px)] flex-col ${size === 'sm' && !max ? '' : 'h-full max-sm:max-h-none'}`;
  const inner = (
    <>
      <header className="flex items-center justify-between gap-3 border-b border-rule px-[22px] pt-5 pb-3">
        <h2 id={id} className="text-xl font-extrabold font-stretch-[112%]">
          {request ? 'Sent for approval' : title}
        </h2>
        <div className="-mr-2 flex shrink-0 items-center">
          {tools}
          <button type="button" className="icon max-sm:hidden" aria-label={max ? 'Normal size' : 'Maximize'} title={max ? 'Normal size' : 'Maximize'} onClick={() => setMax(!max)}>
            <Glyph name={max ? 'minimize' : 'maximize'} />
          </button>
          <button ref={closeButton} type="button" className="icon" aria-label="Close" title="Close" onClick={onClose} disabled={busy}>
            <Glyph name="close" />
          </button>
        </div>
      </header>
      <div data-body className="min-h-0 flex-1 overflow-y-auto px-[22px] py-3 [&>p]:mb-3 [&>p]:max-w-[64ch]">
        {request ? (
          <SentForApproval request={request} />
        ) : (
          <>
            {children}
            <Diagnostics error={error} />
          </>
        )}
      </div>
      {onSubmit && !request && (
        <div className="flex flex-wrap gap-2 border-t border-rule px-[22px] py-4">
          <button type="submit" className={danger ? 'danger' : 'primary'} disabled={busy || submitDisabled}>
            {busy && <Dots />}
            {submitLabel}
          </button>
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
        </div>
      )}
    </>
  );

  return (
    <dialog
      ref={ref}
      data-checking={checking || undefined}
      className={`${FRAME} ${swap ? '' : FADE} ${SIZES[size]} ${max ? MAX : ''}`}
      aria-labelledby={id}
      onKeyDown={trap}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClose={() => closeRef.current()}
    >
      {plain ? (
        <div className={cls}>{inner}</div>
      ) : (
        <form
          className={cls}
          onSubmit={(e) => {
            e.preventDefault();
            if (onSubmit && !busy) onSubmit();
          }}
        >
          {inner}
        </form>
      )}
    </dialog>
  );
}
