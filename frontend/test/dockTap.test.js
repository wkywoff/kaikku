import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createDockTap } from '../src/lib/dockTap.js';

function node(name, parent = null, attrs = {}) {
  const n = { name, parent, attrs };
  n.closest = (selector) => {
    const attr = selector.slice(1, -1);
    for (let p = n; p; p = p.parent) if (attr in p.attrs) return p;
    return null;
  };
  return n;
}

function setup() {
  const page = node('page');
  const dock = node('dock', page);
  dock.getBoundingClientRect = () => ({ top: 600 });
  dock.contains = (n) => {
    for (let p = n; p; p = p.parent) if (p === dock) return true;
    return false;
  };
  const line = node('synced line', page, { 'data-seek': '' });
  return {
    dock,
    seekBar: node('seek bar', dock),
    word: node('word', line),
    plainLine: node('unsynced line', page),
    tap: createDockTap(() => dock),
  };
}

function click(target) {
  return {
    target,
    canceled: false,
    stopPropagation() {
      this.canceled = true;
    },
    preventDefault() {},
  };
}

const down = (target, clientY = 650) => ({ type: 'pointerdown', clientY, target });

test('a tap on a synced line leaves the hidden bar hidden, anywhere on the screen', () => {
  const { word, tap } = setup();
  assert.equal(tap.wakes(down(word, 650), true), false);
  assert.equal(tap.wakes(down(word, 200), true), false);
  const e = click(word);
  tap.click(e);
  assert.equal(e.canceled, false, 'the line gets the click and jumps');
});

test('with the bar shown, a tap on a line keeps it shown a while longer', () => {
  const { word, tap } = setup();
  assert.equal(tap.wakes(down(word), false), true);
});

test('a tap elsewhere brings the bar back; over the bar, that tap does nothing else', () => {
  const { seekBar, plainLine, tap } = setup();
  assert.equal(tap.wakes(down(plainLine, 650), true), true);
  const e = click(seekBar);
  tap.click(e);
  assert.equal(e.canceled, true, 'the bar that came back under the finger is not pressed');

  assert.equal(tap.wakes(down(seekBar, 650), false), true);
  const next = click(seekBar);
  tap.click(next);
  assert.equal(next.canceled, false, 'the next tap reaches the bar');
});

test('above the bar, the tap that brings it back still reaches what it was on', () => {
  const { plainLine, tap } = setup();
  assert.equal(tap.wakes(down(plainLine, 200), true), true);
  const e = click(plainLine);
  tap.click(e);
  assert.equal(e.canceled, false);
});

test('scrolling, keys and state changes bring the bar back', () => {
  const { word, tap } = setup();
  for (const e of [{ type: 'pointercancel', target: word }, { type: 'wheel', target: word }, { type: 'keydown', target: word }, undefined]) {
    assert.equal(tap.wakes(e, true), true);
  }
});
