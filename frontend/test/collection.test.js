import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';

const storage = new Map([['kaikku_token', 'token']]);
global.localStorage = { getItem: (k) => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) };
global.location = { pathname: '/', search: '' };
global.history = { state: null, pushState() {}, replaceState() {} };
const listeners = {};
const listen = (type, fn) => (listeners[type] ||= []).push(fn);
global.window = { addEventListener: listen };
global.document = { visibilityState: 'visible', addEventListener: listen };
function setVisible(visible) {
  document.visibilityState = visible ? 'visible' : 'hidden';
  listeners.visibilitychange.forEach((fn) => fn());
}
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const server = {
  me: { username: 'ann', is_admin: false, can_upload: true, lastfm_scrobble: true },
  liked: ['1', '2'],
  albums: ['a1'],
  artists: ['r1'],
  successors: {},
  playlists: { mine: [{ id: 'p1', title: 'Mine' }], others: [] },
};
const down = new Set();
const held = new Map();
const asked = [];
const answers = {
  '/api/me': () => server.me,
  '/api/me/collection': () => ({ liked: server.liked, albums: server.albums, artists: server.artists, successors: server.successors }),
  '/api/playlists': () => server.playlists,
};
const without = (list, id) => list.filter((x) => x !== id);
global.fetch = async (url, { method = 'GET' } = {}) => {
  asked.push(`${method} ${url}`);
  if (down.has(url)) throw new TypeError('Failed to fetch');
  const read = method === 'GET' ? structuredClone(answers[url]()) : null;
  await held.get(`${method} ${url}`);
  const song = url.match(/\/me\/liked\/(\w+)$/)?.[1];
  if (song) server.liked = method === 'PUT' ? [...without(server.liked, song), song] : without(server.liked, song);
  const person = url.match(/\/users\/(\w+)\/follow$/)?.[1];
  return { ok: true, status: read || person ? 200 : 204, headers: new Headers(), json: async () => read || { id: person, i_follow: method === 'PUT' } };
};
function hold(request) {
  let release;
  held.set(request, new Promise((resolve) => (release = resolve)));
  return () => {
    held.delete(request);
    release();
    return settle();
  };
}

const { loadAccount } = await import('../src/lib/stores/account.js');
const { me } = await import('../src/lib/stores/me.js');
const { likedIds, likedCount, savedAlbumIds, followedIds, playlists, collectionLoaded, collectionTried, playlistsLoaded, loadCollection, toggleLike, toggleFollowPerson } =
  await import('../src/lib/stores/collection.js');

const settle = async () => {
  for (let i = 0; i < 20; i++) await null;
};
const pass = async (ms) => {
  mock.timers.tick(ms);
  await settle();
};

const MINUTE = 60000;
const likes = () => [...get(likedIds)].sort();

test('an app started without a connection fills the library once the server answers', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    for (const url of Object.keys(answers)) down.add(url);
    await loadAccount();
    assert.equal(get(collectionTried), true, 'pages stop waiting');
    assert.equal(get(collectionLoaded), false, 'but do not say that nothing is liked');
    assert.equal(get(me), null);

    down.delete('/api/me/collection');
    await pass(1000);
    assert.deepEqual([...get(likedIds)], ['1', '2']);
    assert.deepEqual([...get(savedAlbumIds)], ['a1']);
    assert.deepEqual([...get(followedIds)], ['r1']);
    assert.equal(get(collectionLoaded), true, 'playlists that fail do not hold back the likes');
    assert.equal(get(playlistsLoaded), false);

    down.clear();
    await pass(2000);
    assert.deepEqual(get(playlists), server.playlists);
    assert.deepEqual(get(me), server.me, 'uploads, admin mode and scrobbling are back');

    asked.length = 0;
    await pass(MINUTE);
    assert.deepEqual(asked, [], 'nothing is asked again after an answer');
  } finally {
    mock.timers.reset();
  }
});

test('likes and playlists from another device show up when the app is opened again after a while', async () => {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    await loadAccount();
    server.liked = ['2', '3'];
    server.playlists = { mine: [{ id: 'p1', title: 'Mine' }, { id: 'p2', title: 'From the phone' }], others: [] };
    asked.length = 0;

    setVisible(false);
    mock.timers.tick(MINUTE);
    setVisible(true);
    assert.deepEqual(asked, [], 'a glance at another tab asks for nothing');

    setVisible(false);
    mock.timers.tick(10 * MINUTE);
    setVisible(true);
    await settle();
    assert.deepEqual(likes(), ['2', '3']);
    assert.equal(get(playlists).mine.length, 2);
    assert.equal(asked.length, 2);
  } finally {
    mock.timers.reset();
  }
});

test('a refresh does not undo a like that is still being saved', async () => {
  server.liked = ['1'];
  await loadCollection();
  const saved = hold('PUT /api/me/liked/5');
  const pressed = toggleLike('5');
  await loadCollection();
  assert.deepEqual(likes(), ['1', '5'], 'the server has not heard of it yet');

  const answered = hold('GET /api/me/collection');
  const refreshed = loadCollection();
  await settle();
  await saved();
  await pressed;
  await answered();
  await refreshed;
  assert.deepEqual(likes(), ['1', '5'], 'saved, but the answer was read before that');

  server.liked = ['1'];
  await loadCollection();
  assert.deepEqual(likes(), ['1'], 'unliked on another device since');
});

test('a refresh during a press covers every version of a reissued song', async () => {
  server.liked = [];
  server.successors = { old1: 'fresh', old2: 'fresh' };
  await loadCollection();
  const saved = hold('PUT /api/me/liked/old1');
  const pressed = toggleLike('old1');
  await loadCollection();
  assert.deepEqual(likes(), ['fresh', 'old1', 'old2']);
  await saved();
  await pressed;
  server.successors = {};
});

test('a reissued song counts as one, whatever its versions', async () => {
  server.liked = ['old1', 'old2', 'fresh', 'other'];
  server.successors = { old1: 'fresh', old2: 'fresh', unliked: 'elsewhere' };
  await loadCollection();
  assert.equal(get(likedCount), 2);
  server.successors = {};
});

test('a refused press goes back to what the server has', async () => {
  server.liked = ['1'];
  await loadCollection();
  down.add('/api/me/liked/1');
  await toggleLike('1');
  assert.deepEqual(likes(), ['1']);
  await Promise.all([toggleLike('1'), toggleLike('1')]);
  assert.deepEqual(likes(), ['1'], 'two refused presses in a row change nothing either');

  down.add('/api/me/liked/7');
  const pressed = toggleLike('7');
  server.liked = ['1', '7'];
  await loadCollection();
  await pressed;
  assert.deepEqual(likes(), ['1', '7'], 'refused here, but liked on another device meanwhile');
  down.clear();
  server.liked = [];
  await loadCollection();
  assert.deepEqual(likes(), []);
});

test('following a person back brings their playlists at once', async () => {
  server.playlists = { mine: [], others: [{ id: 'f1', title: 'By a friend' }] };
  assert.deepEqual(await toggleFollowPerson({ id: 'u2', i_follow: false }), { id: 'u2', i_follow: true });
  await settle();
  assert.deepEqual(get(playlists).others.map((p) => p.id), ['f1']);
});
