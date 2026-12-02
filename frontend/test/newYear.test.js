import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isNewYear, msUntilNextDay } from '../src/lib/stores/newYear.js';

test('hat days are 31 December and 1 January, local time', () => {
  assert.equal(isNewYear(new Date(2026, 11, 30, 23, 59)), false);
  assert.equal(isNewYear(new Date(2026, 11, 31, 0, 0)), true);
  assert.equal(isNewYear(new Date(2027, 0, 1, 23, 59)), true);
  assert.equal(isNewYear(new Date(2027, 0, 2, 0, 0)), false);
  assert.equal(isNewYear(new Date(2027, 11, 1)), false);
  assert.equal(isNewYear(new Date(2027, 2, 31)), false);
});

test('next check is at the next local midnight', () => {
  assert.equal(msUntilNextDay(new Date(2026, 11, 30, 23, 0)), 60 * 60 * 1000);
  assert.equal(msUntilNextDay(new Date(2026, 11, 31, 0, 0)), 24 * 60 * 60 * 1000);
});
