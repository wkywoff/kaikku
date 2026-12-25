import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
const { api } = await import('../src/lib/api.js');
const { matchSongs } = await import('../src/lib/importMatch.js');

const songs = (n) => Array.from({ length: n }, (_, i) => ({ title: String(i) }));
const settle = () => new Promise((resolve) => setImmediate(resolve));

let asked = [];
let broken = () => false;
let canceled = false;
api.importMatch = async (tracks) => {
  asked.push(tracks.map((t) => t.title).join(' '));
  const failed = tracks.flatMap(({ title }, k) => (broken(title) ? [k] : []));
  if (failed.length === tracks.length) throw new Error('deezer search failed');
  return { matches: tracks.map(({ title }) => (broken(title) || title === '7' ? null : { id: title })), failed };
};

async function run(list, known = []) {
  mock.timers.enable({ apis: ['setTimeout'] });
  asked = [];
  canceled = false;
  const steps = [];
  let matches;
  matchSongs(list, known, { stopped: () => canceled, onProgress: (n) => steps.push(n) }).then((found) => (matches = found));
  try {
    for (let i = 0; i < 100 && !matches; i++) {
      await settle();
      mock.timers.tick(1000);
    }
  } finally {
    mock.timers.reset();
  }
  return { matches, steps };
}

test('only the songs whose search failed are asked for again', async () => {
  let times = 0;
  broken = (title) => title === '3' && ++times < 3;
  const { matches, steps } = await run(songs(25));
  assert.deepEqual(asked, [songs(20).map((s) => s.title).join(' '), '3', '20 21 22 23 24']);
  assert.deepEqual(matches.map((m) => m && m.id), songs(25).map(({ title }) => (title === '7' ? null : title)));
  assert.deepEqual(steps, [0, 20, 25]);
});

test('a song that could not be checked is not taken for a missing one and can be checked later', async () => {
  broken = (title) => title === '3' || title === '5';
  const first = await run(songs(8));
  assert.equal(asked.length, 3);
  assert.deepEqual(first.matches.map((m) => (m ? m.id : m)), ['0', '1', '2', undefined, '4', undefined, '6', null]);

  broken = () => false;
  const { matches, steps } = await run(songs(8), first.matches);
  assert.deepEqual(asked, ['3 5']);
  assert.deepEqual(matches.map((m) => m && m.id), ['0', '1', '2', '3', '4', '5', '6', null]);
  assert.deepEqual(steps, [6, 8]);
});

test('closing the window stops the search', async () => {
  broken = () => (canceled = true);
  await run(songs(60));
  assert.equal(asked.length, 1);
});
