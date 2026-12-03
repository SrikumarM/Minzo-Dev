// SPDX-License-Identifier: Apache-2.0
import { createRoot } from 'react-dom/client';
import App from './app.jsx';
import './app.css';
import { cached } from './lib/prefs.js';
import { cached as cachedIdentity, apply as applyIdentity } from './lib/identity.js';
import { api } from './lib/api.js';

cached(); // the last visit's theme and motion, before the server answers
cachedIdentity(); // the last visit's name, logo and branding, before the server answers

// The public identity endpoint needs no session, so the sign-in page is branded too. A failure
// (offline, first paint) leaves the cached or default look in place.
api('/api/org/identity')
  .then(applyIdentity)
  .catch(() => {});

createRoot(document.getElementById('root')).render(<App />);
