import { test } from 'node:test';
import assert from 'node:assert/strict';
import { onScreen } from '../src/lib/onScreen.js';

const frames = new Map();
let lastFrame = 0;
global.requestAnimationFrame = (run) => (frames.set(++lastFrame, run), lastFrame);
global.cancelAnimationFrame = (id) => frames.delete(id);
function nextFrame() {
  const due = [...frames.values()];
  frames.clear();
  for (const run of due) run();
  return due.length;
}
let resize;
global.ResizeObserver = class {
  constructor(run) {
    resize = run;
  }
  observe() {}
  disconnect() {
    resize = () => {};
  }
};

function page() {
  const listeners = {};
  const main = {
    scrollTop: 0,
    getBoundingClientRect: () => ({ top: 64, bottom: 864 }),
    addEventListener: (type, fn) => (listeners[type] = fn),
    removeEventListener: (type) => delete listeners[type],
  };
  const list = { closest: () => main, getBoundingClientRect: () => ({ top: 64 + 400 - main.scrollTop }) };
  return { main, list, listeners, scrollTo: (y) => ((main.scrollTop = y), listeners.scroll()) };
}

test('the list hears what part of it is on screen, once a frame, and measures only when sizes may have changed', () => {
  const { list, listeners, scrollTo } = page();
  const said = [];
  const params = (look) => ({ look, measure: () => said.push('measure') });
  const action = onScreen(list, params((part) => said.push(part)));
  nextFrame();
  assert.deepEqual(said.splice(0), ['measure', { top: -400, bottom: 400 }]);

  scrollTo(1000);
  scrollTo(5000);
  assert.equal(nextFrame(), 1);
  assert.deepEqual(said.splice(0), [{ top: 4600, bottom: 5400 }]);

  resize();
  nextFrame();
  assert.deepEqual(said.splice(0), ['measure', { top: 4600, bottom: 5400 }]);

  action.update(params(null));
  scrollTo(6000);
  assert.equal(nextFrame(), 0, 'a list drawn whole does not follow the scroll');
  action.update(params((part) => said.push(part)));
  nextFrame();
  assert.deepEqual(said.splice(0), ['measure', { top: 5600, bottom: 6400 }], 'one that grew does again');

  scrollTo(7000);
  action.destroy();
  assert.equal(nextFrame(), 0);
  assert.deepEqual(Object.keys(listeners), []);
});
