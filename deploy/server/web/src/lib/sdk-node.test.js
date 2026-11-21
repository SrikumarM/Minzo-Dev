// SPDX-License-Identifier: Apache-2.0
// The Node task SDK (deploy/client/sdk/node, ADR 0029): the logging commands it writes and the
// environment contract it reads. It runs when the test tree has the SDK at ../../../sdk, that is
// with the whole tree mounted; otherwise it skips.
import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const sdk = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../sdk/node/index.js');
const skip = existsSync(sdk) ? false : 'the SDK is not in this test tree';

// run runs script with the SDK as sdk and env as the whole environment, and returns its stdout.
function run(script, env = {}) {
  return execFileSync(process.execPath, ['-e', `const sdk = require(${JSON.stringify(sdk)});\n${script}`], {
    env: { PATH: process.env.PATH, ...env },
    encoding: 'utf8',
  });
}

test('setVariable, setSecret, logIssue and setResult write escaped logging commands', { skip }, () => {
  const out = run(`
sdk.setVariable('statusCode', '200');
sdk.setVariable('token', 'a;b]c', { secret: true, output: true });
sdk.setSecret('100%\\nsure');
sdk.logIssue('warning', 'slow; retry', { sourcePath: 'src/a.js', lineNumber: 3 });
sdk.setResult('SucceededWithIssues', 'done');
`);
  assert.deepEqual(out.trimEnd().split('\n'), [
    '##ci[task.setvariable variable=statusCode;isSecret=false;isOutput=false]200',
    '##ci[task.setvariable variable=token;isSecret=true;isOutput=true]a%3Bb%5Dc',
    '##ci[task.setsecret]100%25%0Asure',
    '##ci[task.logissue type=warning;sourcepath=src/a.js;linenumber=3]slow%3B retry',
    '##ci[task.complete result=SucceededWithIssues]done',
  ]);
});

test('inputs, variables and secrets follow the environment contract, and secrets leave the environment', { skip }, () => {
  const out = run(
    `
console.log(JSON.stringify({
  message: sdk.getInput('Message'),
  missing: sdk.getInput('nothing') ?? null,
  strict: sdk.getBoolInput('strict'),
  number: sdk.getVariable('Build.BuildNumber'),
  secret: sdk.getVariable('deployToken'),
  leaked: Object.keys(process.env).filter((k) => k.startsWith('MZ_SECRET_')),
}));
try { sdk.getInput('needed', true); } catch (e) { console.log(e.message); }
`,
    { INPUT_MESSAGE: 'hello', INPUT_STRICT: 'TRUE', MZ_VAR_BUILD_BUILDNUMBER: '42', MZ_SECRET_DEPLOYTOKEN: 's3cret' },
  );
  const [json, err] = out.trimEnd().split('\n');
  assert.deepEqual(JSON.parse(json), { message: 'hello', missing: null, strict: true, number: '42', secret: 's3cret', leaked: [] });
  assert.equal(err, 'the input needed is required');
});

test('getConnection reads a connection input, with auth and data keyed by lower-cased field', { skip }, () => {
  const out = run(`console.log(JSON.stringify(sdk.getConnection('webhook')));
try { sdk.getConnection('other'); } catch (e) { console.log(e.message); }`, {
    MZ_CONNECTION_WEBHOOK_URL: 'https://chat.example/hook',
    MZ_CONNECTION_WEBHOOK_SCHEME: 'basic',
    MZ_CONNECTION_WEBHOOK_AUTH_PASSWORD: 'pw',
    MZ_CONNECTION_WEBHOOK_DATA_USERNAME: 'bot',
  });
  const [json, err] = out.trimEnd().split('\n');
  assert.deepEqual(JSON.parse(json), { url: 'https://chat.example/hook', scheme: 'basic', auth: { password: 'pw' }, data: { username: 'bot' } });
  assert.equal(err, 'the input other names no connection this step received');
});
