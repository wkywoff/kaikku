import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ratioAt } from '../src/lib/sliderRatio.js';

test('the thumb travels the bar without its own width', () => {
  assert.equal(ratioAt(6, 212), 0);
  assert.equal(ratioAt(106, 212), 0.5);
  assert.equal(ratioAt(206, 212), 1);
});

test('a pointer outside the bar counts as its end', () => {
  assert.equal(ratioAt(-50, 212), 0);
  assert.equal(ratioAt(500, 212), 1);
});

test('a bar without room has no ratio', () => {
  assert.equal(ratioAt(5, 0), 0);
  assert.equal(ratioAt(5, 12), 0);
});
