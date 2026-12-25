import { test } from 'node:test';
import assert from 'node:assert/strict';
import { pressOutside } from '../src/lib/pressOutside.js';

test('a window closes only on a press that begins and ends outside it', () => {
  const on = {};
  let closed = 0;
  const backdrop = { addEventListener: (type, fn) => (on[type] = fn) };
  const field = {};
  pressOutside(backdrop, () => closed++);
  const press = (from, to) => {
    on.pointerdown({ target: from });
    on.pointerup({ target: to });
    on.click({ target: from === to ? from : backdrop });
    return closed;
  };
  assert.equal(press(field, backdrop), 0, 'a selection dragged past the edge');
  assert.equal(press(backdrop, field), 0, 'a selection begun just outside the edge');
  assert.equal(press(field, field), 0);
  assert.equal(press(backdrop, backdrop), 1);
  on.click({ target: backdrop });
  assert.equal(closed, 2, 'a click without a press, as assistive tools send it');
});
