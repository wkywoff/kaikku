import { test } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.window = { addEventListener() {} };
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const a = { id: '1', name: 'A' };
const b = { id: '2', name: 'B' };
const guest = { id: '7', name: 'Guest' };
const song = (id, contributors) => ({ id, title: `Song ${id}`, artist: 'A', artist_id: '1', contributors, duration_ms: 1000 });
const known = { 11: [a], 12: [a, guest], 13: [a, b] };
let pending = true;
const asked = [];
global.fetch = async (url) => {
  const path = url.replace('/api/discover/', '');
  asked.push(path);
  const json = (data) => ({ ok: true, status: 200, headers: new Headers(), json: async () => data });
  const id = path.match(/^tracks\/(\d+)$/)?.[1];
  if (id) return json(song(id, known[id]));
  return json({ album: { id: '9', title: 'Split' }, tracks: ['11', '12', '13'].map((x) => song(x, [a, b])), names_pending: pending });
};

const { player } = await import('../src/lib/stores/player.js');
let hooks;
player.setHooks = (given) => (hooks = given);
let queue = [];
player.playQueue = (entries) => (queue = entries);
player.patchEntry = (entry, fields) => Object.assign(entry, fields);
const { playAlbum } = await import('../src/lib/library.js');
const settle = () => new Promise((resolve) => setImmediate(resolve));

async function playThrough() {
  await playAlbum('9');
  asked.length = 0;
  for (const entry of queue) hooks.onTrackStart(entry);
  await settle();
  return queue.map((entry) => entry.artist).join('; ');
}

test('artists guessed for a new album are checked when a song starts', async () => {
  assert.equal(await playThrough(), 'A; A, Guest; A, B');
  assert.deepEqual(asked, ['tracks/11', 'tracks/12', 'tracks/13']);
  assert.ok(!JSON.stringify(queue).includes('artistsUnsure'));
});

test('known artists are taken as they are', async () => {
  pending = false;
  assert.equal(await playThrough(), 'A, B; A, B; A, B');
  assert.deepEqual(asked, []);
  assert.ok(!('artistsUnsure' in queue[0]));
});
