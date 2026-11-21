// SPDX-License-Identifier: Apache-2.0
//
// The agent version upload's file names (ADR 0058), parsed in the browser so a name the server
// would refuse never leaves the page. These patterns and the version grammar are the same ones
// internal/server/api/agentnames.go anchors on; agentVersions.test.js runs the same table of
// hostile names the Go test does, so the two cannot drift apart silently.
// Pure: node --test loads it.

// VERSION is one to four dotted numbers with an optional alphanumeric suffix. The suffix holds no
// dot on purpose: with one, minzo-client-linux-amd64-1.4.0-rc.1.tar.gz reads both as version
// 1.4.0-rc.1 of the Linux package and as version 1.4.0-rc.1.tar.gz of the bare binary.
const VERSION = '[0-9]+(?:\\.[0-9]+){0,3}(?:-[0-9A-Za-z]+)?';

// VERSION_MAX is the longest version a name may carry, in characters.
export const VERSION_MAX = 40;

// MAX_UPLOAD is the largest file the server accepts, matching the limit the agent's own downloader
// reads with.
export const MAX_UPLOAD = 256 * 1024 * 1024;

// NAMES are the five accepted names, each anchored on the whole file name.
export const NAMES = [
  { prefix: 'minzo-client-linux-amd64-', suffix: '', name: 'minzo-client-linux-amd64', os: 'linux', arch: 'amd64', kind: 'binary' },
  { prefix: 'minzo-client-windows-amd64-', suffix: '.exe', name: 'minzo-client-windows-amd64.exe', os: 'windows', arch: 'amd64', kind: 'binary' },
  { prefix: 'minzo-client-linux-amd64-', suffix: '.tar.gz', name: 'minzo-client-linux-amd64.tar.gz', os: 'linux', arch: 'amd64', kind: 'package' },
  { prefix: 'install-agent-', suffix: '.sh', name: 'install-agent.sh', os: 'linux', kind: 'script' },
  { prefix: 'install-agent-', suffix: '.ps1', name: 'install-agent.ps1', os: 'windows', kind: 'script' },
].map((f) => ({ ...f, re: new RegExp('^' + escape(f.prefix) + '(' + VERSION + ')' + escape(f.suffix) + '$') }));

function escape(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// parseName returns {version, kind, os, arch, name} for one of the five names, else null.
export function parseName(name) {
  for (const f of NAMES) {
    const m = f.re.exec(name);
    if (m && m[1].length <= VERSION_MAX) return { version: m[1], kind: f.kind, os: f.os, arch: f.arch, name: f.name };
  }
  return null;
}

// namesHelp lists the five accepted names for the upload dialog and its error.
export const namesHelp = () => NAMES.map((f) => f.prefix + '<version>' + f.suffix).join(', ');

// compareVersions orders two versions by their leading dotted numbers, so 1.2.10 is after 1.2.9.
// A version with no leading number sorts before any numbered one, which is what the server's own
// comparison does. Returns a negative number when a is older than b, 0 when they compare equal.
export function compareVersions(a, b) {
  const pa = numbers(a);
  const pb = numbers(b);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const d = (pa[i] ?? 0) - (pb[i] ?? 0);
    if (d !== 0) return d;
  }
  return 0;
}

// numbers are the leading dotted numbers of a version: 1.2.3-rc1 is [1, 2, 3], dev is [].
function numbers(v) {
  const out = [];
  for (const part of String(v ?? '').split('.')) {
    const m = /^[0-9]+/.exec(part);
    if (!m) break;
    out.push(Number(m[0]));
    if (m[0].length !== part.length) break; // 3-rc1: keep the 3, then stop
  }
  return out;
}

// uploadError turns one dropped or chosen file into the reason it cannot be uploaded, or null.
// The size is checked here as well as on the server, so a 256 MiB mistake is not uploaded first.
export function uploadError(file) {
  if (!parseName(file.name)) return `${file.name} is not one of ${namesHelp()}.`;
  if (file.size === 0) return `${file.name} is empty.`;
  if (file.size > MAX_UPLOAD) return `${file.name} is larger than ${MAX_UPLOAD / 1024 / 1024} MiB.`;
  return null;
}

// newestFirst orders versions as the server picks "the newest": by version, not by upload time.
// The list arrives ordered by created_at, so a 1.4.1 uploaded after 1.5.0 would otherwise sit at
// the top and a dialog defaulting to it would say "roll back" while the server, sent no version,
// installed 1.5.0. The sort is stable, so versions that compare equal (1.4.0 and 1.4.0-rc1) keep
// the upload order the server breaks that tie by.
export function newestFirst(items) {
  return [...(items ?? [])].sort((a, b) => compareVersions(b.version, a.version));
}
