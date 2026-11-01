// SPDX-License-Identifier: Apache-2.0
//
// Deployment history of an environment (docs/web-ui.md section 8, ADR 0038 and 0039).

// list shows names as "a, b", or "-" when there are none.
export const list = (names) => (names?.length ? names.join(', ') : '-');
