import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const me = { id: '1', name: 'Me' };
const guest = { id: '7', name: 'Guest' };
const other = { id: '2', name: 'Other' };
const song = (id, title, main, contributors) => ({ id, title, artist: main.name, artist_id: main.id, contributors, duration_ms: 100000, isrc: `ISRC${id}`, album: 'x', cover_url: 'x' });
const songs = {
  71: [song('711', 'Mine', me, [me, guest]), song('712', 'Rare', me), song('713', 'With me', other, [other, me]), song('714', 'Not me', other, [other])],
  72: [song('721', 'Later', me, [me])],
};
const albums = [
  { id: '71', title: 'First', release_date: '2020-01-02', cover_url: 'c71' },
  { id: '72', title: 'Second', release_date: '2021-01-02', cover_url: 'c72' },
  { id: '73', title: 'Broken', release_date: '2022-01-02', cover_url: 'c73' },
];
const asked = [];
const failures = {};
const replies = {};
global.fetch = async (url) => {
  const path = url.replace('/api/discover/', '');
  asked.push(path);
  const json = (data) => ({ ok: true, status: 200, headers: new Headers(), json: async () => data });
  if (failures[path] > 0) {
    failures[path]--;
    return { ok: false, status: 502, headers: new Headers(), json: async () => ({ error: 'deezer is down' }) };
  }
  if (replies[path]) return json(replies[path].shift());
  return json({ tracks: songs[path.match(/albums\/(\d+)\/songs/)[1]] });
};

const { artistTracks, albumTracks, playlistTracks } = await import('../src/lib/tierlist/source.js');
const line = (item) => `${item.id} ${item.artist} (${item.year}) ${item.album.title} ${item.coverUrl} ${item.isrc}`;

test('songs with guests stay in the list, songs of others do not', async () => {
  asked.length = 0;
  const progress = [];
  const { items, failed } = await artistTracks('1', albums.slice(0, 2), { onProgress: (done, total) => progress.push(`${done}/${total}`) });
  assert.deepEqual(items.map(line), [
    '711 Me, Guest (2020) First c71 ISRC711',
    '712 Me (2020) First c71 ISRC712',
    '713 Other, Me (2020) First c71 ISRC713',
    '721 Me (2021) Second c72 ISRC721',
  ]);
  assert.equal(failed, 0);
  assert.deepEqual(progress, ['0/2', '1/2', '2/2']);
  assert.deepEqual(asked, ['artists/1/albums/71/songs', 'artists/1/albums/72/songs'], 'one short request per release');
});

test('a release that failed is tried once more, and what is still missing is counted', async () => {
  failures['artists/1/albums/72/songs'] = 1;
  failures['artists/1/albums/73/songs'] = 5;
  asked.length = 0;
  const { items, failed } = await artistTracks('1', albums);
  assert.deepEqual(items.map((item) => item.id), ['711', '712', '713', '721']);
  assert.equal(failed, 1);
  assert.equal(asked.length, 5);
});

test('a list left halfway asks for nothing more', async () => {
  asked.length = 0;
  const many = Array.from({ length: 20 }, () => ({ ...albums[0] }));
  await artistTracks('1', many, { cancelled: () => asked.length >= 4 });
  assert.equal(asked.length, 4);
});

test('one release waits for the names of its guests', async () => {
  const bare = song('711', 'Mine', me);
  replies['albums/71'] = [{ album: albums[0], tracks: [bare], names_pending: true }];
  replies['albums/71/spotify?names=1'] = [{ names_pending: true }, { names_pending: false, names: { 711: [me, guest] } }];
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const loading = albumTracks('71');
    for (let i = 0; i < 5; i++) {
      await new Promise((resolve) => setImmediate(resolve));
      mock.timers.tick(1500);
    }
    const { album, items } = await loading;
    assert.equal(album.title, 'First');
    assert.deepEqual(items.map((item) => item.artist), ['Me, Guest']);
  } finally {
    mock.timers.reset();
  }
});

test('names of a release put out again are asked for by its new ID', async () => {
  const bare = song('751', 'Mine', me);
  replies['albums/74'] = [{ album: { ...albums[0], id: '75' }, tracks: [bare], names_pending: true }];
  replies['albums/75/spotify?names=1'] = [{ names_pending: false, names: { 751: [me, guest] } }];
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    asked.length = 0;
    const loading = albumTracks('74');
    for (let i = 0; i < 5; i++) {
      await new Promise((r) => setImmediate(r));
      mock.timers.tick(5000);
    }
    const { items } = await loading;
    assert.deepEqual(asked, ['albums/74', 'albums/75/spotify?names=1']);
    assert.equal(items[0].artist, 'Me, Guest');
  } finally {
    mock.timers.reset();
  }
});

test('songs of different artists with one title both stay in a playlist', async () => {
  const hello = (id, by, ms) => ({ ...song(id, 'Hello', by, [by]), duration_ms: ms });
  replies['/api/playlists/5'] = [{ id: '5', title: 'Mix', tracks: [hello('1', me, 295000), hello('2', guest, 297000), { ...hello('3', me, 296000), isrc: 'ANOTHER' }] }];
  const { items } = await playlistTracks('5');
  assert.deepEqual(items.map((item) => item.id), ['1', '2']);
});
