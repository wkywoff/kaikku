import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { createLongPress, longpress } from '../src/lib/longpress.js';

test('a held finger fires after the delay, at the place it was pressed', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const fired = [];
    const p = createLongPress((at) => fired.push(at));
    p.down(10, 20);
    mock.timers.tick(499);
    assert.equal(fired.length, 0);
    p.move(14, 22);
    mock.timers.tick(1);
    assert.deepEqual(fired, [{ x: 10, y: 20 }]);
  } finally {
    mock.timers.reset();
  }
});

test('moving the finger (scrolling), lifting it or a native menu cancels', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    let fired = 0;
    const p = createLongPress(() => fired++);
    p.down(0, 0);
    p.move(0, 30);
    mock.timers.tick(1000);
    p.down(0, 0);
    mock.timers.tick(200);
    p.cancel();
    mock.timers.tick(1000);
    assert.equal(fired, 0);
  } finally {
    mock.timers.reset();
  }
});

test('holding a drag handle still does not open the menu of its row', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const listeners = {};
    let menus = 0;
    longpress({ addEventListener: (type, fn) => (listeners[type] = fn) }, () => menus++);
    const press = (target) => {
      listeners.pointerdown({ pointerType: 'touch', button: 0, clientX: 0, clientY: 0, target });
      mock.timers.tick(1000);
      return menus;
    };
    const inside = (selector) => ({ closest: (wanted) => (wanted === selector ? {} : null) });
    assert.equal(press(inside('.grip')), 0);
    assert.equal(press(inside('.title')), 1, 'anywhere else on the row it opens');
  } finally {
    mock.timers.reset();
  }
});
