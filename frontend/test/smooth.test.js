import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { writable } from 'svelte/store';
import { createSmoothTime, glideStepMs } from '../src/lib/stores/player/smooth.js';

const FRAME_MS = 5;
const names = ['window', 'requestAnimationFrame', 'cancelAnimationFrame'];
const originals = Object.fromEntries(names.map((name) => [name, globalThis[name]]));

beforeEach(() => {
  globalThis.window = { innerWidth: 1000, devicePixelRatio: 1 };
  globalThis.requestAnimationFrame = (fn) => setTimeout(fn, FRAME_MS);
  globalThis.cancelAnimationFrame = (id) => clearTimeout(id);
});

afterEach(() => {
  for (const name of names) {
    if (originals[name] === undefined) delete globalThis[name];
    else globalThis[name] = originals[name];
  }
});

function playing(t, duration) {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const audio = { time: 0 };
  const state = writable({ isPlaying: true, currentTime: 0, duration });
  const shown = [];
  const smoothTime = createSmoothTime(state, () => audio.time);
  const unsubscribe = smoothTime.subscribe((time) => shown.push(time));
  const run = (ms) => {
    for (let i = 0; i < ms; i++) {
      audio.time += 0.001;
      t.mock.timers.tick(1);
    }
  };
  return { audio, smoothTime, state, shown, run, unsubscribe };
}

test('a glide takes one step per pixel of a bar as wide as the window', () => {
  assert.equal(glideStepMs(250), 100);
  assert.equal(glideStepMs(3600), 400);
  assert.equal(glideStepMs(5), 16);
  assert.equal(glideStepMs(0), 400);
  assert.equal(glideStepMs(NaN), 400);
  window.devicePixelRatio = 2;
  assert.equal(glideStepMs(250), 50);
});

test('the bar rests between the seconds of the track', (t) => {
  const { shown, run, unsubscribe } = playing(t, 100);
  run(990);
  const count = shown.length;
  assert.ok(shown.at(-1) < 0.05);
  run(600);
  assert.equal(shown.at(-1), 1);
  assert.ok(shown.length > count + 3);
  const rested = shown.length;
  run(400);
  assert.equal(shown.length, rested);
  unsubscribe();
});

test('the move to the next second is gradual', (t) => {
  const { shown, run, unsubscribe } = playing(t, 100);
  run(5600);
  const steps = shown.slice(1).map((time, i) => time - shown[i]);
  assert.ok(steps.every((step) => step >= 0 && step < 0.4), String(steps));
  assert.equal(shown.at(-1), 5);
  unsubscribe();
});

test('a seek shows the exact place in the next frame, however small it is', (t) => {
  const { audio, smoothTime, state, shown, run, unsubscribe } = playing(t, 200);
  run(1600);
  for (const time of [90.7, 90.8, 90.6]) {
    audio.time = time;
    smoothTime.jump();
    state.update((s) => ({ ...s, currentTime: time }));
    run(FRAME_MS + 1);
    assert.ok(Math.abs(shown.at(-1) - time) < 0.02, `${shown.at(-1)} instead of ${time}`);
  }
  run(1000);
  assert.equal(shown.at(-1), 91);
  unsubscribe();
});

test('a pause leaves the bar where it is, and a seek on pause moves it', (t) => {
  const { smoothTime, state, shown, run, unsubscribe } = playing(t, 200);
  run(1700);
  state.update((s) => ({ ...s, isPlaying: false, currentTime: 1.7 }));
  const count = shown.length;
  run(1000);
  assert.equal(shown.length, count);
  assert.equal(shown.at(-1), 1);
  smoothTime.jump();
  state.update((s) => ({ ...s, currentTime: 1.8 }));
  assert.equal(shown.at(-1), 1.8);
  unsubscribe();
});

test('the next track starts from its beginning', (t) => {
  const { audio, state, shown, run, unsubscribe } = playing(t, 200);
  run(3600);
  audio.time = 0;
  state.update((s) => ({ ...s, currentTime: 0 }));
  run(FRAME_MS + 1);
  assert.ok(shown.at(-1) < 0.02);
  unsubscribe();
});

test('a small step back of the audio clock does not move the bar', (t) => {
  const { audio, state, shown, run, unsubscribe } = playing(t, 200);
  run(2500);
  audio.time = 1.9;
  state.update((s) => ({ ...s, currentTime: 1.9 }));
  run(50);
  assert.equal(shown.at(-1), 2);
  unsubscribe();
});

test('nothing runs after the last subscriber leaves', (t) => {
  const { shown, run, unsubscribe } = playing(t, 200);
  run(300);
  unsubscribe();
  const count = shown.length;
  run(2000);
  assert.equal(shown.length, count);
});
