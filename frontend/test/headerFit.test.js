import { test } from 'node:test';
import assert from 'node:assert/strict';
import { headerFit } from '../src/lib/image.js';

test('headerFit warns about small or oddly shaped header images', () => {
  assert.deepEqual(headerFit(2660, 1140), { small: false, shape: false });
  assert.deepEqual(headerFit(1500, 640), { small: false, shape: false });
  assert.deepEqual(headerFit(1200, 515), { small: true, shape: false });
  assert.deepEqual(headerFit(2000, 2000), { small: false, shape: true });
  assert.deepEqual(headerFit(4000, 1000), { small: false, shape: true });
});
