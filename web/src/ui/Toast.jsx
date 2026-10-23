// SPDX-License-Identifier: Apache-2.0
//
// Toasts: the note that an action finished ("Token revoked"), shown for 5 s at the bottom of the
// window and announced politely to screen readers (R6). Errors stay beside the action that failed.
// Toasts wraps the signed-in app; useToast() returns toast(text) to any screen under it.
import { createContext, useCallback, useContext, useState } from 'react';

const ToastContext = createContext(() => {});
export const useToast = () => useContext(ToastContext);

let next = 0;

export function Toasts({ children }) {
  const [list, setList] = useState([]);
  const toast = useCallback((text) => {
    const id = ++next;
    setList((l) => [...l, { id, text }]);
    setTimeout(() => setList((l) => l.filter((t) => t.id !== id)), 5000);
  }, []);
  return (
    <ToastContext.Provider value={toast}>
      {children}
      <div className="toasts" role="status">
        {list.map((t) => (
          <p key={t.id} className="toast">
            {t.text}
          </p>
        ))}
      </div>
    </ToastContext.Provider>
  );
}
