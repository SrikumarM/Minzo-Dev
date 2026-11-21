// SPDX-License-Identifier: Apache-2.0
//
// @ci/task-sdk: the Node SDK of plugin tasks (docs/plugin-sdk.md, ADR 0029). The agent ships it
// and puts it on NODE_PATH, so a bundle need not vendor it. It reads the environment contract and
// writes ##mz[...] logging commands on stdout; it has no dependencies.
'use strict';

const fs = require('fs');
const path = require('path');

// Secrets reach the process as MZ_SECRET_<NAME>. They are captured and deleted on load, so a child
// process the task starts does not inherit them.
const secrets = {};
for (const key of Object.keys(process.env)) {
  if (key.startsWith('MZ_SECRET_')) {
    secrets[key.slice('MZ_SECRET_'.length)] = process.env[key];
    delete process.env[key];
  }
}

// envKey maps a name to its environment form: upper case, every other character than A-Z, 0-9
// and _ (such as . and space) as _.
function envKey(name) {
  return String(name).toUpperCase().replace(/[^A-Z0-9_]/g, '_');
}

// escape encodes a property value or message for a logging command; % goes first.
function escape(value) {
  return String(value)
    .replace(/%/g, '%25')
    .replace(/;/g, '%3B')
    .replace(/\r/g, '%0D')
    .replace(/\n/g, '%0A')
    .replace(/]/g, '%5D');
}

// command writes one logging command; props are written in their order, empty ones left out.
function command(name, props, message) {
  const list = Object.entries(props || {})
    .filter(([, v]) => v !== undefined && v !== null && v !== '')
    .map(([k, v]) => `${k}=${escape(v)}`);
  process.stdout.write(`##mz[${name}${list.length ? ' ' + list.join(';') : ''}]${escape(message ?? '')}\n`);
}

function getInput(name, required) {
  const value = process.env['INPUT_' + envKey(name)];
  if (value === undefined || value === '') {
    if (required) throw new Error(`the input ${name} is required`);
    return undefined;
  }
  return value;
}

function getBoolInput(name, required) {
  const value = getInput(name, required);
  return value !== undefined && value.trim().toLowerCase() === 'true';
}

// getPathInput resolves a relative path against the working directory, which the agent sets to
// System.DefaultWorkingDirectory.
function getPathInput(name, required) {
  const value = getInput(name, required);
  return value === undefined ? undefined : path.resolve(value);
}

function getVariable(name) {
  const key = envKey(name);
  return key in secrets ? secrets[key] : process.env['MZ_VAR_' + key];
}

function setVariable(name, value, opts) {
  const o = opts || {};
  command('task.setvariable', { variable: name, isSecret: o.secret ? 'true' : 'false', isOutput: o.output ? 'true' : 'false' }, value);
}

function setSecret(value) {
  command('task.setsecret', {}, value);
}

// getConnection reads the connection a connection:<kind> input names. auth holds its secret
// values and data the others, keyed by the lower-cased field name, such as auth.token and
// data.username.
function getConnection(input) {
  const prefix = `MZ_CONNECTION_${envKey(input)}_`;
  const url = process.env[prefix + 'URL'];
  if (url === undefined) throw new Error(`the input ${input} names no connection this step received`);
  const conn = { url, scheme: process.env[prefix + 'SCHEME'] || '', auth: {}, data: {} };
  for (const [key, value] of Object.entries(process.env)) {
    if (!key.startsWith(prefix)) continue;
    const rest = key.slice(prefix.length);
    if (rest.startsWith('AUTH_')) conn.auth[rest.slice(5).toLowerCase()] = value;
    else if (rest.startsWith('DATA_')) conn.data[rest.slice(5).toLowerCase()] = value;
  }
  return conn;
}

function logIssue(type, message, opts) {
  const o = opts || {};
  command('task.logissue', { type, sourcepath: o.sourcePath, linenumber: o.lineNumber, columnnumber: o.columnNumber, code: o.code }, message);
}

// setResult reports the step's result. A process that exits non-zero fails the step whatever
// result it set.
function setResult(result, message) {
  command('task.complete', { result }, message);
}

// which finds tool on PATH, with the PATHEXT extensions on Windows.
function which(tool, required) {
  const exts = process.platform === 'win32' ? ['', ...(process.env.PATHEXT || '.EXE;.CMD;.BAT').split(';')] : [''];
  const dirs = path.isAbsolute(tool) ? [''] : (process.env.PATH || '').split(path.delimiter).filter(Boolean);
  for (const dir of dirs) {
    for (const ext of exts) {
      const file = path.join(dir, tool + ext);
      try {
        if (fs.statSync(file).isFile()) return file;
      } catch {
        // not here
      }
    }
  }
  if (required) throw new Error(`the tool ${tool} is not on PATH`);
  return undefined;
}

module.exports = { getInput, getBoolInput, getPathInput, getVariable, setVariable, setSecret, getConnection, logIssue, setResult, which };
