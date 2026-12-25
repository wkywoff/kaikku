import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.window = { addEventListener() {} };
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const server = { liked: ['3', '2', '1'], successors: {}, title: 'Song' };
let asked = 0;
let answer = Promise.resolve();
const songOf = (id) => server.successors[id] || id;
const versions = (id) => [songOf(id), ...Object.keys(server.successors).filter((old) => songOf(old) === songOf(id))];
global.fetch = async (url) => {
  const json = (data) => ({ ok: true, status: 200, headers: new Headers(), json: async () => data });
  if (url === '/api/me/liked') {
    asked++;
    const tracks = server.liked.map((id) => ({ id, title: `${server.title} ${id}` }));
    await answer;
    return json({ tracks });
  }
  if (url === '/api/me/collection') return json({ liked: server.liked.flatMap(versions), successors: server.successors, albums: [], artists: [] });
  if (url === '/api/playlists') return json({ mine: [], others: [] });
  if (url.startsWith('/api/me/liked/')) return { ok: true, status: 204, headers: new Headers() };
  return { ok: false, status: 404, headers: new Headers(), json: async () => ({ error: 'not found' }) };
};

const { clearPageCaches } = await import('../src/lib/lru.js');
const { likedIds, loadCollection, toggleLike } = await import('../src/lib/stores/collection.js');
const { likedSongs, loadLikedSongs, playLiked } = await import('../src/lib/stores/likedSongs.js');
const { player } = await import('../src/lib/stores/player.js');

const shown = () => get(likedSongs)?.map((r) => r.deezerId).join('') ?? null;
const requests = async (run) => {
  const before = asked;
  await run();
  return asked - before;
};
const MINUTE = 60000;

test('the list is kept: opened again it is there at once, and the server is asked again only after a while', async () => {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    await loadCollection();
    assert.equal(shown(), null);
    assert.equal(await requests(() => Promise.all([loadLikedSongs(), loadLikedSongs()])), 1);
    assert.equal(shown(), '321');
    mock.timers.tick(MINUTE);
    assert.equal(await requests(loadLikedSongs), 0);

    mock.timers.tick(10 * MINUTE);
    server.title = 'Renamed';
    let release;
    answer = new Promise((resolve) => (release = resolve));
    const refreshed = loadLikedSongs();
    assert.equal(shown(), '321', 'the kept list stays on screen meanwhile');
    release();
    await refreshed;
    assert.equal(get(likedSongs)[0].title, 'Renamed 3');
  } finally {
    mock.timers.reset();
  }
});

test('a request that hangs does not hold up the next visit', async () => {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    clearPageCaches();
    let release;
    answer = new Promise((resolve) => (release = resolve));
    const hanging = loadLikedSongs();
    answer = Promise.resolve();
    mock.timers.tick(MINUTE / 2);
    server.title = 'Asked later';
    assert.equal(await requests(loadLikedSongs), 1);
    release();
    await hanging;
    assert.equal(get(likedSongs)[0].title, 'Asked later 3', 'the late answer does not bring the old list back');
  } finally {
    mock.timers.reset();
  }
});

test('Play pressed twice on a slow connection waits for the list', async () => {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    const { loadLikedSongs: load, likedSongs: list } = await import('../src/lib/stores/likedSongs.js?slow');
    const answers = [];
    const slow = () => (answer = new Promise((resolve) => answers.push(resolve)));
    slow();
    const first = load();
    mock.timers.tick(MINUTE);
    slow();
    const second = load();
    answers[0]();
    await first;
    assert.equal(get(list)?.length, 3, 'the first answer counts, a newer one is still on its way');
    answers[1]();
    await second;
  } finally {
    mock.timers.reset();
  }
});

test('a song unliked and liked again is fetched to get its new place', async () => {
  await loadLikedSongs();
  await toggleLike('2');
  await toggleLike('2');
  server.liked = ['2', '3', '1'];
  assert.equal(shown(), '321', 'the page that is open does not jump');
  assert.equal(await requests(loadLikedSongs), 1);
  assert.equal(shown(), '231');
  server.liked = ['3', '2', '1'];
  await loadCollection();
});

test('a song liked elsewhere is fetched, an unliked one just goes', async () => {
  server.liked = ['4', '3', '1'];
  await loadCollection();
  assert.equal(shown(), '31');
  assert.equal(await requests(loadLikedSongs), 1);
  assert.equal(shown(), '431');
});

test('another version of a reissued song is not a song that is missing', async () => {
  server.successors = { 1: 'fresh', older: 'fresh' };
  await loadCollection();
  assert.ok(get(likedIds).has('fresh'));
  assert.equal(await requests(loadLikedSongs), 0);
  assert.equal(shown(), '431');
  server.successors = {};
});

test('an edit made here is seen at once, and a failed refresh keeps the list', async () => {
  clearPageCaches();
  answer = Promise.reject(new TypeError('Failed to fetch'));
  await assert.rejects(loadLikedSongs(), /Failed to fetch/);
  assert.equal(shown(), '431');
  answer = Promise.resolve();
  server.title = 'Edited';
  assert.equal(await requests(loadLikedSongs), 1);
  assert.equal(get(likedSongs)[0].title, 'Edited 4');
});

test('Play on the Liked Songs card starts from the kept list', async () => {
  let played = '';
  player.playQueue = (entries) => (played = entries.map((e) => e.deezerId).join(''));
  await loadCollection();
  assert.equal(await requests(playLiked), 0);
  assert.equal(played, '431');

  server.liked = ['5', '4', '3', '1'];
  await loadCollection();
  assert.equal(await requests(playLiked), 1, 'but not without a song liked elsewhere');
  assert.equal(played, '5431');
});
