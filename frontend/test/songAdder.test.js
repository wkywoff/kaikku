import { test } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
const { api } = await import('../src/lib/api.js');
const { createSongAdder } = await import('../src/lib/songAdder.js');

test('a part whose answer was lost is not added twice when the server is asked to skip known songs', async () => {
  const saved = [];
  let lost = true;
  global.fetch = async (_, { body }) => {
    const { deezer_ids: part, skip_existing: skip } = JSON.parse(body);
    saved.push(...part.filter((id) => !skip || !saved.includes(id)));
    if (lost) throw new TypeError('Failed to fetch');
    return { ok: true, status: 200, headers: new Headers(), json: async () => ({}) };
  };
  const songs = Array.from({ length: 70 }, (_, i) => String(i));
  const adder = createSongAdder('p', songs, { download: false, skipExisting: true });
  await assert.rejects(adder.run(), /Failed to fetch/);
  lost = false;
  await adder.run();
  assert.deepEqual(saved, songs);
});

test('a second run goes on from the part that failed, without repeating songs', async () => {
  const songs = Array.from({ length: 130 }, (_, i) => String(i));
  const saved = [];
  let failAt = 2;
  api.addToPlaylist = async (id, part) => {
    if (--failAt === 0) throw new TypeError('Failed to fetch');
    saved.push(...part);
  };
  const steps = [];
  const adder = createSongAdder('p', songs, {});
  await assert.rejects(adder.run((done) => steps.push(done)), /Failed to fetch/);
  assert.equal(adder.added, 50);
  await adder.run((done) => steps.push(done));
  assert.deepEqual(saved, songs);
  assert.deepEqual(steps, [50, 100, 130]);
});
