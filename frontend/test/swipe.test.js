import { test } from 'node:test';
import assert from 'node:assert/strict';
import { decideSwipe, swipeTrack } from '../src/lib/swipe.js';

test('far enough or a quick flick changes the song, a nudge does not', () => {
  assert.equal(decideSwipe({ dx: -150, dt: 600, width: 400 }), 'next');
  assert.equal(decideSwipe({ dx: 150, dt: 600, width: 400 }), 'prev');
  assert.equal(decideSwipe({ dx: -60, dt: 80, width: 400 }), 'next');
  assert.equal(decideSwipe({ dx: -60, dt: 400, width: 400 }), null);
  assert.equal(decideSwipe({ dx: -20, dt: 10, width: 400 }), null);
});

globalThis.requestAnimationFrame ??= () => 1;
globalThis.cancelAnimationFrame ??= () => {};
globalThis.Element ??= class {};

function fakeNode() {
  const listeners = {};
  return {
    style: {},
    offsetWidth: 300,
    classList: { add() {}, remove() {} },
    addEventListener: (type, fn) => (listeners[type] = fn),
    removeEventListener: (type) => delete listeners[type],
    fire: (type, event) => listeners[type](event),
  };
}

test('the click that ends a swipe is swallowed, the next tap is not', () => {
  const node = fakeNode();
  swipeTrack(node, {});
  const touch = (x, timeStamp) => ({ touches: [{ clientX: x, clientY: 0 }], target: {}, timeStamp, preventDefault() {} });
  const nudge = () => {
    node.fire('touchstart', touch(200, 0));
    node.fire('touchmove', touch(180, 400));
    node.fire('touchend', { timeStamp: 500 });
  };
  const clickPasses = () => {
    let passes = true;
    node.fire('click', { preventDefault: () => (passes = false), stopImmediatePropagation() {} });
    return passes;
  };

  nudge();
  assert.equal(clickPasses(), false);

  nudge();
  node.fire('touchstart', touch(200, 1000));
  node.fire('touchend', { timeStamp: 1050 });
  assert.equal(clickPasses(), true);
});
