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
const songsOf = {};
const gone = new Set();
const refuse = (status, error) => ({ ok: false, status, headers: new Headers(), json: async () => ({ error }) });
function addToPlaylist(id, { deezer_ids: songs, download }) {
  if (!songsOf[id]) return refuse(404, 'playlist not found');
  if (!songs.length || songs.length > 200) return refuse(400, 'deezer_ids: 1–200 song IDs are required');
  if (songs.some((song) => gone.has(song))) return refuse(404, 'track lookup failed: not found on deezer');
  songsOf[id].push(...songs);
  if (download !== false) downloads.push(...songs);
  return { ok: true, status: 200, headers: new Headers(), json: async () => ({ added: songs.length }) };
}
const downloads = [];
global.fetch = async (url, { method = 'GET', body } = {}) => {
  asked.push(`${method} ${url}`);
  if (down.has(url)) throw new TypeError('Failed to fetch');
  const playlist = url.match(/\/playlists\/(\w+)\/tracks$/)?.[1];
  if (playlist) {
    await held.get(`${method} ${url}`);
    return addToPlaylist(playlist, JSON.parse(body));
  }
  if (method === 'POST' && url === '/api/playlists') {
    const created = { id: `new${Object.keys(songsOf).length}`, title: JSON.parse(body).title };
    songsOf[created.id] = [];
    return { ok: true, status: 201, headers: new Headers(), json: async () => created };
  }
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

const { refreshAfterOutage } = await import('../src/lib/refresh.js');
const { loadAccount } = await import('../src/lib/stores/account.js');
const { me } = await import('../src/lib/stores/me.js');
const { likedIds, likedCount, savedAlbumIds, followedIds, playlists, collectionLoaded, collectionTried, playlistsLoaded, loadCollection, toggleLike, toggleSaveAlbum, toggleFollowPerson, addToPlaylist: copyInto, createPlaylist } =
  await import('../src/lib/stores/collection.js');
const { toasts } = await import('../src/lib/stores/toast.js');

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

test('once the connection is back, pages ask again for what they could not get', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    let refreshed = 0;
    const leave = refreshAfterOutage(() => refreshed++);
    await loadCollection();
    assert.equal(refreshed, 0, 'no outage, nothing to repeat');
    down.add('/api/me/collection');
    await loadCollection();
    await pass(1000);
    down.clear();
    await pass(2000);
    assert.equal(refreshed, 1);
    leave();
    down.add('/api/me/collection');
    await loadCollection();
    down.clear();
    await pass(1000);
    assert.equal(refreshed, 1, 'a page that was left is not asked');
  } finally {
    mock.timers.reset();
  }
});

test('following a person back brings their playlists at once', async () => {
  server.playlists = { mine: [], others: [{ id: 'f1', title: 'By a friend' }] };
  assert.deepEqual(await toggleFollowPerson({ id: 'u2', i_follow: false }), { id: 'u2', i_follow: true });
  await settle();
  assert.deepEqual(get(playlists).others.map((p) => p.id), ['f1']);
});

const numbered = (n) => Array.from({ length: n }, (_, i) => `s${i}`);
const requestsTo = (id) => asked.filter((request) => request === `POST /api/playlists/${id}/tracks`).length;

test('a playlist longer than one request takes is copied whole and in order', async () => {
  asked.length = 0;
  const songs = numbered(460);
  const playlist = await createPlaylist(songs);
  await settle();
  assert.deepEqual(songsOf[playlist.id], songs);
  assert.equal(requestsTo(playlist.id), 10);
  assert.ok(asked.includes('GET /api/playlists'), 'the list of playlists knows about it');
  assert.deepEqual(downloads, [], 'hundreds of songs are not downloaded at once');

  songsOf.short = [];
  assert.equal(await copyInto({ id: 'short', title: 'Short' }, ['s1', 's2']), true);
  assert.deepEqual(downloads, ['s1', 's2']);
});

test('while a long copy runs, one message counts the songs', async () => {
  songsOf.long = [];
  const seen = [];
  const stop = toasts.subscribe((message) => seen.push(message));
  seen.length = 0;
  await copyInto({ id: 'long', title: 'Long' }, numbered(120));
  stop();
  assert.deepEqual(seen.slice(0, -1).map(({ text }) => Number(text.match(/\d+/)[0])), [0, 50, 100, 120]);
  assert.equal(new Set(seen.slice(0, -1).map(({ id }) => id)).size, 1, 'the text changes in place');
  assert.notEqual(seen.at(-1).id, seen[0].id);
});

test('a copy cut off half way says how many songs made it', async () => {
  songsOf.half = [];
  const songs = numbered(300);
  const url = '/api/playlists/half/tracks';
  const push = songsOf.half.push.bind(songsOf.half);
  songsOf.half.push = (...added) => {
    push(...added);
    if (songsOf.half.length >= 100) down.add(url);
  };
  assert.equal(await copyInto({ id: 'half', title: 'Half' }, songs), false);
  down.clear();
  assert.deepEqual(songsOf.half.slice(), songs.slice(0, 100));
  assert.match(get(toasts).text, /100 .*300.*Half/);
  assert.equal(get(toasts).kind, 'error');
});

test('a song that is gone from Deezer does not hold back the rest of the copy', async () => {
  const songs = numbered(120);
  gone.add('s70');
  const playlist = await createPlaylist(songs);
  assert.deepEqual(songsOf[playlist.id], without(songs, 's70'));
  assert.match(get(toasts).text, /119 .*120/);

  songsOf.one = [];
  assert.equal(await copyInto({ id: 'one', title: 'One' }, ['s70']), false);
  assert.match(get(toasts).text, /not found on deezer/, 'a single song says why');
  gone.clear();
});

test('a playlist deleted meanwhile is not asked again and again', async () => {
  asked.length = 0;
  assert.equal(await copyInto({ id: 'deleted', title: 'Deleted' }, numbered(120)), false);
  assert.equal(requestsTo('deleted'), 1);
  assert.equal(get(toasts).text, 'playlist not found');
});

test('one press removes an album saved under its old and its new ID', async () => {
  server.albums = ['62', '68', 'a1'];
  await loadCollection();
  asked.length = 0;
  await toggleSaveAlbum('62', ['62', '62', '68']);
  assert.deepEqual([...get(savedAlbumIds)], ['a1']);
  assert.deepEqual(asked, ['DELETE /api/me/albums/62', 'DELETE /api/me/albums/68']);
  asked.length = 0;
  await toggleSaveAlbum('62', ['62', '62', '68']);
  assert.deepEqual([...get(savedAlbumIds)].sort(), ['62', 'a1']);
  assert.deepEqual(asked, ['PUT /api/me/albums/62']);
});
