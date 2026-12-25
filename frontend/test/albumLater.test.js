import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const asked = [];
let answers = [];
global.fetch = async (url) => {
  asked.push(url.replace('/api/discover/albums/', ''));
  const answer = answers.shift();
  if (!answer) throw new TypeError('Failed to fetch');
  return { ok: true, status: 200, headers: new Headers(), json: async () => answer };
};

const { fillInLater } = await import('../src/lib/albumLater.js');

const opened = (pending) => ({
  album: { title: 'Album', label: 'Deezer says' },
  rows: ['1', '2'].map((id) => ({ deezerId: id, artists: [{ id: 'a', name: 'Artist' }], plays: 0 })),
  pending,
});
const both = [{ id: 'a', name: 'Artist' }, { id: 'g', name: 'Guest' }];
const settle = () => new Promise((resolve) => setImmediate(resolve));

async function watch(pending, looks, { leaveAfter = Infinity } = {}) {
  asked.length = 0;
  answers = [...looks];
  mock.timers.enable({ apis: ['setTimeout'] });
  const seen = [];
  let open = true;
  const done = fillInLater('9', opened(pending), {
    stillOpen: () => open,
    apply: ({ album, rows }) => seen.push(`${album.label}: ${rows.map((r) => `${r.artists.map((a) => a.name).join('+')} ${r.plays}`).join(', ')}`),
  });
  try {
    for (let i = 0; i < 100; i++) {
      if (i === leaveAfter) open = false;
      mock.timers.tick(4000);
      await settle();
    }
    await done;
  } finally {
    mock.timers.reset();
  }
  return seen;
}

test('names appear as they come, without waiting for the numbers', async () => {
  const seen = await watch({ names: true, numbers: true }, [
    { pending: true, names_pending: true, names: { 1: both } },
    { pending: true, names_pending: false, names: { 1: both, 2: both } },
    { pending: false, names_pending: false, label: 'Spotify says', plays: { 1: 500 } },
  ]);
  assert.deepEqual(seen, ['Deezer says: Artist+Guest 0, Artist 0', 'Deezer says: Artist+Guest 0, Artist+Guest 0', 'Spotify says: Artist+Guest 500, Artist+Guest 0']);
  assert.deepEqual(asked, ['9/spotify?names=1', '9/spotify?names=1', '9/spotify']);
});

test('nothing is asked for when the page came complete', async () => {
  assert.deepEqual(await watch({ names: false, numbers: false }, []), []);
  assert.deepEqual(asked, []);
});

test('a failed question is asked again', async () => {
  const seen = await watch({ names: true, numbers: false }, [null, { pending: false, names_pending: false, names: { 2: both } }]);
  assert.deepEqual(seen, ['Deezer says: Artist 0, Artist+Guest 0']);
  assert.equal(asked.length, 2);
});

test('guessed artists are marked until their names come', async () => {
  let page;
  answers = [{ pending: false, names_pending: false, names: { 1: both } }];
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { rows, ...rest } = opened({ names: true, numbers: false });
    const done = fillInLater('9', { ...rest, rows: rows.map((r) => ({ ...r, artistsUnsure: true })) }, { stillOpen: () => true, apply: (next) => (page = next) });
    mock.timers.tick(4000);
    await done;
  } finally {
    mock.timers.reset();
  }
  assert.deepEqual(page.rows.map((r) => r.artistsUnsure), [false, true]);
});

test('questions stop when the page is left', async () => {
  const waiting = { pending: true, names_pending: true, names: {} };
  await watch({ names: true, numbers: true }, Array(50).fill(waiting), { leaveAfter: 2 });
  assert.equal(asked.length, 2);
});
