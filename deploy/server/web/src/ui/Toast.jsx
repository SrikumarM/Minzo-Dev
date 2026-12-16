// SPDX-License-Identifier: Apache-2.0
//
// Toasts: the note that an action finished ("Token revoked"), shown for 5 s at the bottom of the
// window and announced politely to screen readers (R6). Errors stay beside the action that failed.
// Toasts wraps the signed-in app; useToast() returns toast(text) to any screen under it. corner is a
// node that stays under them in the same corner (the upload card), so neither covers the other.
import { createContext, useCallback, useContext, useState } from 'react';

const ToastContext = createContext(() => {});
export const useToast = () => useContext(ToastContext);

let next = 0;

export function Toasts({ corner, children }) {
  const [list, setList] = useState([]);
  const toast = useCallback((text) => {
    const id = ++next;
    setList((l) => [...l, { id, text }]);
    setTimeout(() => setList((l) => l.filter((t) => t.id !== id)), 5000);
  }, []);
  return (
    <ToastContext.Provider value={toast}>
      {children}
      <div className="fixed right-[18px] bottom-[18px] left-[18px] pointer-events-none z-60 flex flex-col items-end gap-2">
        <div className="flex flex-col items-end gap-2" role="status">
          {list.map((t) => (
            <p key={t.id} className="pointer-events-auto max-w-[360px] rounded-ctl bg-brand px-4 py-[11px] text-on-ink shadow-toast transition-[opacity,translate] duration-[180ms] ease-out starting:translate-y-2 starting:opacity-0">
              {t.text}
            </p>
          ))}
        </div>
        {corner}
      </div>
    </ToastContext.Provider>
  );
}
