// SPDX-License-Identifier: Apache-2.0
//
// The opening page: the application's name letter by letter over three growing dots. The server writes
// it into index.html (web/embed.go), so it shows before the app's script has loaded. useSplash(loading,
// moving) puts that element back when a sign-in loads the session, and takes it away once the session
// is there and the landing page is found (moving); a redirect inside the app does not bring it back.
import { useLayoutEffect } from 'react';
import { snapshot } from '../lib/identity.js';

const splash = document.getElementById('splash');

export function useSplash(loading, moving) {
  useLayoutEffect(() => {
    if (!loading && !moving) return splash?.remove();
    if (!loading || !splash || splash.isConnected) return;
    // The name may have changed since the server wrote the page; a new one appears as a whole.
    const name = splash.querySelector('.splash-name');
    const now = snapshot().appName.trim().replace(/\s+/g, ' ');
    if (name.textContent !== now) {
      const whole = document.createElement('i');
      whole.textContent = now;
      name.replaceChildren(whole);
      name.classList.toggle('long', [...now].length > 18);
    }
    document.body.append(splash); // which plays it from the start
  }, [loading, moving]);
}
