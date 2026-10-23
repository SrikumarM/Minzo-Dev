// SPDX-License-Identifier: Apache-2.0
//
// The Agents screen shows an agent Offline once it stops talking to the server: the harness runs
// with CI_HEARTBEAT_TIMEOUT=15s, and the screen polls every 15 s.
import { test, expect, as, control, seed } from '../setup.mjs';

test.use({ storageState: as('admin') });

test('spare-01 shows Offline after it stops', async ({ page }) => {
  const spare = seed().agents.find((a) => a.name === 'spare-01');
  await page.goto('/agents');
  const row = page.getByRole('row').filter({ hasText: 'spare-01' });
  await expect(row).toContainText('Idle');
  await control(`/agents/${spare.index}/stop`);
  await expect(row).toContainText('Offline', { timeout: 60_000 });
});
