// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { hasBinaries, installCommands, kind, platform, shortName, sizeText } from './downloads.js';
import { match } from './router.js';

test('platform names the OS and architecture, or the OS alone for a script', () => {
  assert.equal(platform({ os: 'linux', arch: 'amd64' }), 'Linux x64');
  assert.equal(platform({ os: 'windows', arch: 'amd64' }), 'Windows x64');
  assert.equal(platform({ os: 'windows' }), 'Windows');
  assert.equal(platform({ os: 'freebsd', arch: 'riscv' }), 'freebsd riscv');
});

test('kind tells binaries, the Linux package and install scripts apart', () => {
  assert.equal(kind('minzo-client-linux-amd64'), 'Agent binary');
  assert.equal(kind('minzo-client-windows-amd64.exe'), 'Agent binary');
  assert.equal(kind('minzo-client-linux-amd64.tar.gz'), 'Linux package');
  assert.equal(kind('install-agent.sh'), 'Install script');
  assert.equal(kind('install-agent.ps1'), 'Install script');
});

test('shortName drops the platform of a binary and of nothing else', () => {
  assert.equal(shortName('minzo-client-linux-amd64'), 'minzo-client');
  assert.equal(shortName('minzo-client-windows-amd64.exe'), 'minzo-client.exe');
  assert.equal(shortName('minzo-client-linux-amd64.tar.gz'), 'minzo-client-linux-amd64.tar.gz');
  assert.equal(shortName('install-agent.sh'), 'install-agent.sh');
});

test('hasBinaries is true only when a binary or package is offered, not just install scripts', () => {
  assert.equal(hasBinaries(undefined), false);
  assert.equal(hasBinaries([]), false);
  assert.equal(hasBinaries([{ name: 'install-agent.sh' }, { name: 'install-agent.ps1' }]), false);
  assert.equal(hasBinaries([{ name: 'install-agent.sh' }, { name: 'minzo-client-linux-amd64' }]), true);
  assert.equal(hasBinaries([{ name: 'minzo-client-linux-amd64.tar.gz' }]), true);
});

test('sizeText uses binary units', () => {
  assert.equal(sizeText(0), '0 B');
  assert.equal(sizeText(1023), '1023 B');
  assert.equal(sizeText(2048), '2.0 KiB');
  assert.equal(sizeText(12 * 1024 * 1024), '12 MiB');
  assert.equal(sizeText(5.5 * 1024 * 1024), '5.5 MiB');
});

test('installCommands fill the server address, drop a trailing slash and pass only the URL (script prompts for the rest)', () => {
  const c = installCommands('https://ci.example.test/');
  assert.equal(c.linux.split('\n')[0], 'curl -fsSL https://ci.example.test/download/install-agent.sh -o install-agent.sh');
  assert.equal(c.linux.split('\n')[1], 'sudo bash install-agent.sh https://ci.example.test');
  assert.match(c.windows, /-Url https:\/\/ci\.example\.test$/);
  assert.match(c.windows, /download\/install-agent\.ps1 -OutFile/);
  // The run line must keep the .\ prefix so PowerShell runs it from the current directory.
  assert.equal(c.windows.split('\n')[1], '.\\install-agent.ps1 -Url https://ci.example.test');
  // The token and pool must not appear on the command line: the script prompts for them.
  assert.doesNotMatch(c.linux + c.windows, /<TOKEN>|<POOL>/);
});

test('the route is /agents/binaries', () => {
  assert.equal(match('/agents/binaries').name, 'binaries');
  assert.equal(match('/agents/binaries/install').name, 'binaries-install');
  assert.equal(match('/agents').name, 'agents');
});
