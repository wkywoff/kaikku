import { test } from 'node:test';
import assert from 'node:assert/strict';
import { whenSeen } from '../src/lib/whenSeen.js';

test('the end of a list acts each time it comes near, not when it leaves', () => {
  let seen;
  let watching = false;
  global.IntersectionObserver = class {
    constructor(run) {
      seen = (...states) => run(states.map((isIntersecting) => ({ isIntersecting })));
    }
    observe() {
      watching = true;
    }
    disconnect() {
      watching = false;
    }
  };
  let acts = 0;
  const { destroy } = whenSeen({}, () => acts++);
  seen(false);
  assert.equal(acts, 0);
  seen(true);
  seen(false);
  seen(false, true);
  assert.equal(acts, 2);
  assert.ok(watching);
  destroy();
  assert.equal(watching, false);
});
