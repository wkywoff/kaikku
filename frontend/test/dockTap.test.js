import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createDockTap } from '../src/lib/dockTap.js';

function node(name, parent = null) {
  const n = { name, parent, isConnected: true, clicks: 0 };
  n.click = () => n.clicks++;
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
  const seekBar = node('seek bar', dock);
  const line = node('lyrics line', page);
  return { dock, seekBar, line, tap: createDockTap(() => dock) };
}

function click(target) {
  return {
    target,
    stopped: false,
    prevented: false,
    stopPropagation() {
      this.stopped = true;
    },
    preventDefault() {
      this.prevented = true;
    },
  };
}

test('a tap on a lyrics line over the hidden bar goes to the line, not to the bar that comes back under the finger', () => {
  const { seekBar, line, tap } = setup();
  tap.down({ type: 'pointerdown', clientY: 650, target: line }, true);
  const e = click(seekBar);
  tap.click(e);
  assert.ok(e.stopped && e.prevented, 'the click on the seek bar is canceled');
  assert.equal(line.clicks, 1, 'the line under the finger gets the click');
});

test('the next tap, with the bar shown, reaches the bar', () => {
  const { seekBar, line, tap } = setup();
  tap.down({ type: 'pointerdown', clientY: 650, target: line }, true);
  tap.click(click(seekBar));
  tap.down({ type: 'pointerdown', clientY: 650, target: seekBar }, false);
  const e = click(seekBar);
  tap.click(e);
  assert.ok(!e.stopped && !e.prevented);
  assert.equal(line.clicks, 1);
});

test('a tap on the fading bar itself only brings it back', () => {
  const { seekBar, tap } = setup();
  tap.down({ type: 'pointerdown', clientY: 650, target: seekBar }, true);
  const e = click(seekBar);
  tap.click(e);
  assert.ok(e.stopped && e.prevented);
  assert.equal(seekBar.clicks, 0);
});

test('a click that lands where the finger went down is left alone', () => {
  const { line, tap } = setup();
  tap.down({ type: 'pointerdown', clientY: 650, target: line }, true);
  const e = click(line);
  tap.click(e);
  assert.ok(!e.stopped && !e.prevented);
  assert.equal(line.clicks, 0);
});

test('taps above the bar, keys and taps with the bar shown change nothing', () => {
  const { seekBar, line, tap } = setup();
  for (const [down, hidden] of [
    [{ type: 'pointerdown', clientY: 300, target: line }, true],
    [{ type: 'keydown', target: line }, true],
    [undefined, true],
    [{ type: 'pointerdown', clientY: 650, target: line }, false],
  ]) {
    tap.down(down, hidden);
    const e = click(seekBar);
    tap.click(e);
    assert.ok(!e.stopped && !e.prevented);
  }
  assert.equal(line.clicks, 0);
});
