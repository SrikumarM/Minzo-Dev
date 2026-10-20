// SPDX-License-Identifier: Apache-2.0
//
// WebhookNotify@1 — example plugin task using the Node task SDK (sdk/node).
// The SDK package name is pending the final product name (open item O1).
const sdk = require('@ci/task-sdk');

async function main() {
  const conn = sdk.getConnection('webhook');          // { url, scheme, auth, data }
  const text = sdk.getInput('message', true);
  const severity = sdk.getInput('severity') || 'info';

  const res = await fetch(conn.url, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({
      text,
      severity,
      build: sdk.getVariable('Build.BuildNumber'),
      pipeline: sdk.getVariable('Build.DefinitionName'),
    }),
  });

  sdk.setVariable('statusCode', String(res.status), { output: true });
  if (!res.ok) {
    sdk.setResult('Failed', `webhook returned HTTP ${res.status}`);
    return;
  }
  sdk.setResult('Succeeded', 'notification sent');
}

main().catch((err) => sdk.setResult('Failed', err.message));
