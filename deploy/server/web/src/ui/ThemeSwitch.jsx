// SPDX-License-Identifier: Apache-2.0
//
// ThemeSwitch: the top bar's moon or sun, which turns the page dark or light with one click and saves
// that as the user's own Theme preference (ADR 0045), as My account > Preferences does. The icon is the
// look a click gives. "Follow the system" stays a choice of Preferences.
// Props: className.
import { useSyncExternalStore } from 'react';
import { api } from '../lib/api.js';
import { settings, use as applyPrefs } from '../lib/prefs.js';
import { useAction } from '../hooks.js';
import { Glyph } from './Glyph.jsx';
import { Tip } from './Tip.jsx';
import { useToast } from './Toast.jsx';

// The page itself says which look it has, so the icon is right whoever changed it: this button,
// Preferences, the organization's default or the system.
const system = matchMedia('(prefers-color-scheme: dark)');
const isDark = () => (document.documentElement.dataset.theme ?? (system.matches ? 'dark' : 'light')) === 'dark';
function subscribe(changed) {
  const root = new MutationObserver(changed);
  root.observe(document.documentElement, { attributeFilter: ['data-theme'] });
  system.addEventListener('change', changed);
  return () => {
    root.disconnect();
    system.removeEventListener('change', changed);
  };
}

export function ThemeSwitch({ className }) {
  const dark = useSyncExternalStore(subscribe, isDark);
  const act = useAction();
  const toast = useToast();
  const label = dark ? 'Switch to light mode' : 'Switch to dark mode';
  const flip = async () => {
    if (act.busy) return;
    const before = { ...settings };
    const theme = dark ? 'light' : 'dark';
    applyPrefs({ ...before, theme });
    // A PUT replaces the document, so the user's other choices go back with it.
    const done = await act.run(async () => {
      const { overrides } = await api('/api/me/preferences');
      return api('/api/me/preferences', { method: 'PUT', body: { ...overrides, theme } });
    });
    applyPrefs(done ? done.value : before);
    if (!done) toast('The theme could not be saved. Try again.');
  };
  return (
    <Tip label={label}>
      <button type="button" aria-label={label} className={className} onClick={flip}>
        <Glyph name={dark ? 'sun' : 'moon'} />
      </button>
    </Tip>
  );
}
