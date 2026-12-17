// SPDX-License-Identifier: Apache-2.0
//
// The branding runtime (rebrand R4): it paints the active branding's token overrides onto the
// app.css custom properties. A branding stores only the tokens it changes; Minzo default changes
// nothing, so its overrides are empty and the shipped look shows unchanged.
//
// The generated CSS mirrors app.css's three selectors so dark mode keeps working: the light
// overrides in :root, the dark ones both under the prefers-color-scheme block (guarded so an
// explicit light choice still wins) and under [data-theme="dark"]. It is applied through a
// constructed stylesheet in document.adoptedStyleSheets, which sits after app.css and so wins at
// equal specificity. That path is not an inline <style>, so the Content-Security-Policy
// (style-src 'self') allows it; a browser without constructable stylesheets simply keeps the
// shipped look.

const FONTS = {
  geist: "'Geist Variable', system-ui, sans-serif",
  montserrat: "'Montserrat Variable', system-ui, sans-serif",
  system: 'system-ui, -apple-system, sans-serif',
};

let sheet;

// tokenLines turns a {name: value} override map into "--name: value;" declarations, skipping a
// token name that is not a plain identifier so nothing can break out of the rule.
function tokenLines(map) {
  if (!map || typeof map !== 'object') return '';
  return Object.entries(map)
    .filter(([k, v]) => /^[a-z0-9-]{1,20}$/.test(k) && typeof v === 'string' && v.length <= 40 && !/[;{}]/.test(v))
    .map(([k, v]) => `--${k}: ${v};`)
    .join('');
}

// css builds the full override sheet for branding b ({font, radius, light, dark}).
function css(b) {
  const font = FONTS[b.font] || FONTS.geist;
  const radius = /^[0-9]{1,2}px$/.test(b.radius || '') ? b.radius : '10px';
  const base = `--font-sans: ${font}; --radius-panel: ${radius};`;
  return (
    `:root{${base}${tokenLines(b.light)}}` +
    `@media (prefers-color-scheme: dark){:root:not([data-theme="light"]){${tokenLines(b.dark)}}}` +
    `:root[data-theme="dark"]{${tokenLines(b.dark)}}`
  );
}

// applyBranding paints branding b onto the page. Safe to call before the DOM is ready and on a
// browser without constructable stylesheets: it does nothing there and the shipped look stays.
export function applyBranding(b) {
  if (!b || typeof document === 'undefined') return;
  const text = css(b);
  try {
    if (!sheet) {
      sheet = new CSSStyleSheet();
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    }
    sheet.replaceSync(text);
  } catch {
    // No constructable stylesheets (or CSP blocks the fallback): keep the shipped look.
  }
}

// SHIPPED is Minzo default's light brand and accent, the app.css values a branding with no override
// of its own shows. A preview must use these, not var(--brand), which holds the active branding.
const SHIPPED = { brand: '#1b2a4a', accent: '#1f4fd8' };

// paletteOf returns branding b's own light brand and accent, each falling back to the shipped value.
export const paletteOf = (b) => ({ brand: b?.light?.brand || SHIPPED.brand, accent: b?.light?.accent || SHIPPED.accent });

// fontFamily is exported so the preferences font override can set --font-sans to the same families.
export const fontFamily = (name) => FONTS[name] || null;

// appNameProblem is why the server would refuse a new application name (org.go checkAppName), or ''.
// An empty one is not a problem to show yet.
export const appNameProblem = (name) =>
  [...name].length > 20
    ? `Use at most 20 characters, spaces and symbols included; this is ${[...name].length}.`
    : /[^\p{L}\p{M}\p{N}]{2}/u.test(name)
      ? 'Use only one space or symbol in a row.'
      : '';
