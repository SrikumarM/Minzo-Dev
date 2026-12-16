// SPDX-License-Identifier: Apache-2.0
//
// The Downloads page's text (ADR 0041): what to call a package's platform and size, and the install
// commands of docs/agents.md with the server's address filled in. Pure: node --test loads it.

const OS = { linux: 'Linux', windows: 'Windows' };
const ARCH = { amd64: 'x64' };

// platform is "Linux x64" for a package that has an architecture, else just the OS ("Windows").
export const platform = (p) => [OS[p.os] ?? p.os, ARCH[p.arch] ?? p.arch].filter(Boolean).join(' ');

// kind tells a binary, the Linux package and an install script apart by file name.
export const kind = (name) => (name.endsWith('.tar.gz') ? 'Linux package' : /^install-agent\./.test(name) ? 'Install script' : 'Agent binary');

// shortName is the name an agent binary is linked, shown and saved under: the command itself,
// minzo-client or minzo-client.exe. Every other file keeps its name.
export const shortName = (name) => name.replace(/^minzo-client-(linux-amd64$|windows-amd64(?=\.exe$))/, 'minzo-client');

// hasBinaries is true when the server offers at least one agent binary or package to install, not
// just install scripts. The Quick install tab is pointless without one: its commands fetch a
// binary this server would not have.
export const hasBinaries = (items) => (items ?? []).some((p) => kind(p.name) !== 'Install script');

export function sizeText(n) {
  if (n < 1024) return n + ' B';
  const units = ['KiB', 'MiB', 'GiB'];
  let v = n;
  let i = -1;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return v.toFixed(v < 10 ? 1 : 0) + ' ' + units[i];
}

// installCommands are the documented install flow with only the server address on the command line;
// the script prompts for the pool and the registration token (hidden, kept out of shell history).
// base is the server's configured public URL, else the page's origin; a trailing slash is dropped.
export function installCommands(base) {
  const url = String(base).replace(/\/+$/, '');
  return {
    linux: [`curl -fsSL ${url}/download/install-agent.sh -o install-agent.sh`, `sudo bash install-agent.sh ${url}`].join('\n'),
    windows: [
      `Invoke-WebRequest -UseBasicParsing ${url}/download/install-agent.ps1 -OutFile install-agent.ps1`,
      `.\\install-agent.ps1 -Url ${url}`,
    ].join('\n'),
  };
}
