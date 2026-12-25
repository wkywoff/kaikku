import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withRowAt } from '../src/lib/rows.js';

const rows = (...ids) => ids.map((itemId) => ({ itemId }));
const ids = (list) => list.map((r) => r.itemId).join('');

test('a song goes to its new place, and back when the server refuses', () => {
  const list = rows('a', 'b', 'c', 'd', 'e');
  const moved = withRowAt(list, list[1], 3);
  assert.equal(ids(moved), 'acdbe');
  assert.equal(ids(withRowAt(moved, list[1], 1)), 'abcde');
  assert.equal(ids(withRowAt(list, list[4], 0)), 'eabcd');
});

test('two refused removals bring both songs back, once each', () => {
  const list = rows('a', 'b', 'c', 'd');
  const left = list.filter((r) => r !== list[1]).filter((r) => r !== list[2]);
  assert.equal(ids(left), 'ad');
  const first = withRowAt(left, list[1], 1);
  assert.equal(ids(withRowAt(first, list[2], 1)), 'acbd');
  assert.equal(ids(withRowAt(list, { itemId: 'b' }, 1)), 'abcd');
});
