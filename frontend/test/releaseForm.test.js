import { test } from 'node:test';
import assert from 'node:assert/strict';
import { changedFields, renewRows, rowsOfDeezerRelease, saveTypedLyrics, typedText, unchangedSince } from '../src/lib/releaseForm.js';
import { pendingRow } from '../src/lib/uploads.js';

const saved = (id, disc = 1, more = {}) => ({ key: id, id, title: `Song ${id}`, durationMs: 1000, disc, open: false, busy: false, ...more });
const divider = (key) => ({ key, sep: true });
const waiting = (name) => pendingRow({ key: name, state: 'uploading' }, name);
const keys = (rows) => rows.map((r) => r.key).join(' ');
const dividers = () => {
  let n = 0;
  return () => `new-${++n}`;
};

test('what was typed while a save was on its way is told from what was not', () => {
  const form = (title, song) => JSON.stringify({ title, artists: ['1'], tracks: [{ id: 'k1', title: song }] });
  const unchanged = unchangedSince(form('Night', 'One'), form('Night', 'One more'));
  assert.equal(unchanged('title'), true);
  assert.equal(unchanged('title', 'artists'), true);
  assert.equal(unchanged('tracks'), false);
  assert.equal(unchanged('title', 'tracks'), false);
});

test('a space just typed at the end of a title is not taken away', () => {
  assert.equal(typedText('Night ', 'Night'), 'Night ');
  assert.equal(typedText('Nihgt', 'Night'), 'Night');
});

test('a save that moved nothing leaves the rows where they are, with what is open and typed in them', () => {
  const first = saved('k1', 1, { key: 'f0-raw.flac', title: 'Song k1 ', open: true, busy: 'file', lyrics: 'new', lyricsInitial: 'old' });
  const rows = [first, waiting('a.flac'), divider('disc-1'), saved('k2'), waiting('b.flac'), divider('disc-2')];
  const next = renewRows(rows, [saved('k1', 1, { durationMs: 5000 }), saved('k2', 2)], { sepKey: assert.fail });
  assert.deepEqual(next, rows);
  assert.equal(next[0], first, 'the same row, for what is still going on with it');
  assert.deepEqual(first, { key: 'f0-raw.flac', id: 'k1', title: 'Song k1 ', durationMs: 5000, disc: 1, open: true, busy: 'file', lyrics: 'new', lyricsInitial: 'old' });
});

test('the order of the server wins, songs on their way stay last on the disc opened for them', () => {
  const rows = [saved('k1'), saved('k2'), divider('disc-1'), waiting('a.flac')];
  assert.equal(keys(renewRows(rows, [saved('k2'), saved('k1'), saved('k3')], { sepKey: assert.fail })), 'k2 k1 k3 disc-1 a.flac');
  assert.equal(keys(renewRows([saved('k1'), waiting('a.flac')], [saved('k1'), saved('k3', 2)], { sepKey: dividers() })), 'k1 new-1 k3 a.flac');
  assert.equal(keys(renewRows([], [saved('k1'), saved('k2', 2), saved('k3', 2)], { sepKey: dividers() })), 'k1 new-1 k2 k3');
});

test('a song that arrived meanwhile stays, as it was typed, whether the answer knows it or not', () => {
  const arrived = saved('k9', 1, { key: 'f0-raw.flac', title: 'Typed' });
  const rows = [saved('502'), arrived, saved('501'), waiting('b.flac')];
  const justIn = (row) => row.id === 'k9';
  for (const answer of [[saved('501'), saved('502')], [saved('501'), saved('502'), saved('k9')]]) {
    const next = renewRows(rows, answer, { justIn });
    assert.equal(keys(next), '501 502 f0-raw.flac b.flac');
    assert.equal(next[2], arrived);
    assert.equal(arrived.title, 'Typed');
  }
  assert.equal(keys(renewRows(rows, [saved('502'), saved('501'), saved('k9')], { justIn })), '502 f0-raw.flac 501 b.flac', 'and where it was put, if nothing else moved');
});

test('a bonus song whose own artists fail to load is not taken for one without them', async () => {
  const tracks = [{ id: '501', title: 'One', album_id: '77', artist_id: '5', artist: 'Band' }, { id: 'k9', title: 'Bonus', album_id: '77' }];
  const [one, bonus] = await rowsOfDeezerRelease(tracks, '77', async (id) => ({ id, artists: [{ id: 6, name: 'Guest' }] }));
  assert.deepEqual(one.artists.map((a) => a.id), ['5']);
  assert.deepEqual(bonus.artists, [{ id: '6', name: 'Guest', picture_url: null }]);
  assert.equal((await rowsOfDeezerRelease(tracks, '77', async () => ({ artists: null })))[1].artists, null);
  await assert.rejects(rowsOfDeezerRelease(tracks, '77', () => Promise.reject(new Error('busy'))));
});

test('the title, date and type of a Deezer release are sent only when one of them changed', () => {
  const was = { title: 'Night', artists: ['1'], released_at: '2020-01-01', record_type: 'album', version_of: '', tracklist: ['501', '502'], bonus: [] };
  assert.deepEqual(changedFields(was, was), {});
  assert.deepEqual(changedFields(was, { ...was, bonus: [{ id: 'k1' }] }), {}, 'songs of its own are saved apart');
  assert.deepEqual(changedFields(was, { ...was, artists: ['1', '2'], tracklist: ['502', '501'], version_of: '9' }), { artists: ['1', '2'], tracklist: ['502', '501'], version_of: '9' });
  assert.deepEqual(changedFields(was, { ...was, record_type: 'ep' }), { title: 'Night', released_at: '2020-01-01', record_type: 'ep' });
  assert.deepEqual(changedFields({ ...was, tracklist: null }, { ...was, tracklist: null }), {});
});

test('lyrics typed while the previous ones are being saved still count as unsaved', async () => {
  const row = { id: 'k1', lyrics: 'one line', lyricsInitial: '' };
  const sent = [];
  const rows = [row, { id: 'k2', lyrics: 'same', lyricsInitial: 'same' }, { id: 'k3' }, { id: null, lyrics: 'x' }];
  await saveTypedLyrics(rows, async (id, text) => {
    sent.push([id, text]);
    row.lyrics = 'one line, two lines';
  });
  assert.deepEqual(sent, [['k1', 'one line']]);
  assert.equal(row.lyricsInitial, 'one line');
  assert.equal(row.lyrics, 'one line, two lines');
});
