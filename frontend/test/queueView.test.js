import { test } from 'node:test';
import assert from 'node:assert/strict';
import { renderSvelte } from './renderSvelte.js';

const storage = new Map();
global.localStorage = { getItem: (k) => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) };
global.location = { pathname: '/', search: '' };
global.history = { state: null, pushState() {}, replaceState() {} };
global.window = { addEventListener() {} };

const songs = (from, to, more = {}) => Array.from({ length: to - from }, (_, i) => ({ deezerId: String(from + i), title: `Song ${from + i}`, artist: 'A', ...more }));

test('a queue of thousands draws its first hundred songs, whichever section they are in', async () => {
  storage.set('kaikku_queue', JSON.stringify({ queue: [...songs(0, 61), ...songs(61, 5000, { autoplay: true })], index: 10 }));
  const html = await renderSvelte('components/QueueView.svelte', {});
  const drawn = [...html.matchAll(/aria-label="[^"]*: Song (\d+)"/g)].map((m) => Number(m[1]));
  assert.deepEqual(drawn, Array.from({ length: 100 }, (_, i) => 11 + i));
  assert.equal([...html.matchAll(/<h3/g)].length, 2);
});
