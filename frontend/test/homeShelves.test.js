import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.window = { addEventListener() {} };
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const server = { liked: ['1'], artists: ['7'] };
const asked = [];
const held = new Map();
const down = new Set();
const incomplete = new Set();
const names = { '/api/me/mixes': 'mixes', '/api/me/releases': 'releases', '/api/me/suggestions': 'suggestions' };
global.fetch = async (url, { method = 'GET' } = {}) => {
  const json = (data) => ({ ok: true, status: 200, headers: new Headers(), json: async () => data });
  if (names[url]) asked.push(names[url]);
  if (down.has(url)) throw new TypeError('Failed to fetch');
  await held.get(`${method} ${url}`);
  if (names[url]) return json({ shelf: names[url], incomplete: incomplete.has(url) });
  if (url === '/api/me/collection') return json({ liked: server.liked, successors: {}, albums: [], artists: server.artists });
  if (url === '/api/playlists') return json({ mine: [], others: [] });
  return { ok: true, status: 204, headers: new Headers() };
};
function hold(request) {
  let release;
  held.set(request, new Promise((resolve) => (release = resolve)));
  return () => {
    held.delete(request);
    release();
  };
}

const { clearPageCaches } = await import('../src/lib/lru.js');
const { loadCollection, toggleFollow, toggleLike } = await import('../src/lib/stores/collection.js');
const { loadShelf } = await import('../src/lib/stores/homeShelves.js');

const MINUTE = 60000;
const ALL = Object.values(names);
const settle = () => new Promise((resolve) => setImmediate(resolve));

async function visit() {
  asked.length = 0;
  await Promise.all(ALL.map(loadShelf));
  return asked.join(' ');
}

async function withClock(run) {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  clearPageCaches();
  try {
    await run();
  } finally {
    held.clear();
    down.clear();
    mock.timers.reset();
  }
}

test('coming back to Home asks for the shelves again only after a while', () =>
  withClock(async () => {
    assert.equal(await visit(), 'mixes releases suggestions');
    await loadCollection();
    assert.equal(await visit(), '', 'the first answer about the collection is not a change');
    mock.timers.tick(9 * MINUTE);
    assert.equal(await visit(), '');
    mock.timers.tick(2 * MINUTE);
    assert.equal(await visit(), 'mixes releases suggestions');
  }));

test('a like changes the mixes, a followed artist the releases and suggestions', () =>
  withClock(async () => {
    await loadCollection();
    await visit();
    await toggleLike('5');
    assert.equal(await visit(), 'mixes');
    await toggleFollow('9');
    assert.equal(await visit(), 'releases suggestions');
    server.liked = ['1', '5', '6'];
    server.artists = ['7', '9'];
    await loadCollection();
    assert.equal(await visit(), 'mixes', 'a like from another device');
  }));

test('what was asked while an artist was being followed is not kept', () =>
  withClock(async () => {
    await loadCollection();
    const save = hold('PUT /api/me/artists/11');
    const following = toggleFollow('11');
    assert.equal(await visit(), 'mixes releases suggestions');
    assert.equal(await visit(), '');
    save();
    await following;
    assert.equal(await visit(), 'releases suggestions');
  }));

test('a failed or hanging request does not hold up the next visit', () =>
  withClock(async () => {
    down.add('/api/me/releases');
    await assert.rejects(loadShelf('releases'));
    await settle();
    down.clear();
    assert.equal((await loadShelf('releases')).shelf, 'releases');

    const answer = hold('GET /api/me/mixes');
    const hanging = loadShelf('mixes');
    assert.equal(loadShelf('mixes'), hanging, 'two visits in a row share one request');
    held.clear();
    mock.timers.tick(MINUTE / 2);
    assert.equal((await loadShelf('mixes')).shelf, 'mixes');
    answer();
    await hanging;
  }));

test('a shelf that came without some artists is asked for again soon', () =>
  withClock(async () => {
    incomplete.add('/api/me/releases');
    await visit();
    assert.equal(await visit(), '', 'not twice in a row');
    mock.timers.tick(MINUTE / 2);
    incomplete.clear();
    assert.equal(await visit(), 'releases');
    mock.timers.tick(MINUTE);
    assert.equal(await visit(), '');
  }));

test('an edit empties the shelves', () =>
  withClock(async () => {
    await visit();
    clearPageCaches();
    assert.equal(await visit(), 'mixes releases suggestions');
  }));
