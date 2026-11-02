// SPDX-License-Identifier: Apache-2.0
import { createRoot } from 'react-dom/client';
import App from './app.jsx';
import './app.css';
import { cached } from './lib/prefs.js';

cached(); // the last visit's theme and motion, before the server answers

createRoot(document.getElementById('root')).render(<App />);
