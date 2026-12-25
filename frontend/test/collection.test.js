import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';

const storage = new Map([['kaikku_token', 'token']]);
global.localStorage = { getItem: (k) => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) };
global.location = { pathname: '/', search: '' };
global.history = { state: null, pushState() {}, replaceState() {} };
const listeners = {};
global.window = { addEventListener: (type, fn) => (listeners[type] ||= []).push(fn) };
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const server = {
  me: { username: 'ann', is_admin: false, can_upload: true, lastfm_scrobble: true },
  liked: ['1', '2'],
  albums: ['a1'],
  artists: ['r1'],
  playlists: { mine: [{ id: 'p1', title: 'Mine' }], others: [] },
};
const down = new Set();
const asked = [];
const answers = {
  '/api/me': () => server.me,
  '/api/me/collection': () => ({ liked: server.liked, albums: server.albums, artists: server.artists, successors: {} }),
  '/api/playlists': () => server.playlists,
};
global.fetch = async (url, { method = 'GET' } = {}) => {
  asked.push(`${method} ${url}`);
  if (down.has(url)) throw new TypeError('Failed to fetch');
  const data = structuredClone(answers[url]());
  return { ok: true, status: 200, headers: new Headers(), json: async () => data };
};

const { loadAccount } = await import('../src/lib/stores/account.js');
const { me } = await import('../src/lib/stores/me.js');
const { likedIds, savedAlbumIds, followedIds, playlists, collectionLoaded, collectionTried, playlistsLoaded } = await import('../src/lib/stores/collection.js');

const settle = async () => {
  for (let i = 0; i < 20; i++) await null;
};
const pass = async (ms) => {
  mock.timers.tick(ms);
  await settle();
};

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
    await pass(60000);
    assert.deepEqual(asked, [], 'nothing is asked again after an answer');
  } finally {
    mock.timers.reset();
  }
});
