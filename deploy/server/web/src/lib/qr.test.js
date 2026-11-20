// SPDX-License-Identifier: Apache-2.0
import test from 'node:test';
import assert from 'node:assert/strict';
import { encode, formatBits, path, rsDivisor, rsRemainder, versionBits } from './qr.js';

test('Reed-Solomon codewords match the ISO/IEC 18004 example (01234567, 1-M)', () => {
  const data = [16, 32, 12, 86, 97, 128, 236, 17, 236, 17, 236, 17, 236, 17, 236, 17];
  assert.deepEqual(rsRemainder(data, rsDivisor(10)), [165, 36, 212, 193, 237, 54, 199, 135, 44, 85]);
});

test('format and version bits match the standard tables', () => {
  assert.equal(formatBits(0).toString(2), '101010000010010');
  assert.equal(versionBits(7).toString(2), '111110010010100');
  assert.equal(versionBits(10).toString(2).padStart(18, '0'), '001010010011010011');
});

const URI = 'otpauth://totp/Minzo%20Dev:dev.tan?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Minzo+Dev';

test('an otpauth URI fits version 6 with finders, timing and the dark module in place', () => {
  const m = encode(URI);
  assert.equal(m.length, 41);
  const finder = (x, y) => {
    for (let dy = 0; dy < 7; dy++)
      for (let dx = 0; dx < 7; dx++) {
        const ring = Math.max(Math.abs(dx - 3), Math.abs(dy - 3));
        assert.equal(m[y + dy][x + dx], ring !== 2, `finder at ${x},${y}`);
      }
  };
  finder(0, 0);
  finder(34, 0);
  finder(0, 34);
  for (let i = 8; i < 33; i++) {
    assert.equal(m[6][i], i % 2 === 0);
    assert.equal(m[i][6], i % 2 === 0);
  }
  assert.equal(m[33][8], true);
  // the two copies of the format bits agree
  const a = [0, 1, 2, 3, 4, 5, 7, 8].map((y) => m[y][8]);
  const b = [40, 39, 38, 37, 36, 35, 34, 33].map((x) => m[8][x]);
  assert.deepEqual(a, b);
});

test('every mask gives a symbol, the same size; text past version 10 is refused', () => {
  for (let k = 0; k < 8; k++) assert.equal(encode(URI, k).length, 41);
  assert.equal(encode('x'.repeat(213)).length, 57);
  assert.throws(() => encode('x'.repeat(214)));
});

test('path draws one square per dark module inside the quiet zone', () => {
  assert.equal(path([[true, false], [false, true]]), 'M4 4h1v1h-1zM5 5h1v1h-1z');
});
