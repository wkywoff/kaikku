import { test } from 'node:test';
import assert from 'node:assert/strict';
import { layoutKey, shownColumns, userCols, moveBorder, loadWidths, saveWidths, loadHidden, saveHidden, toggleHidden } from '../src/lib/trackColumns.js';

const memory = () => {
  const data = new Map();
  return { getItem: (k) => data.get(k) ?? null, setItem: (k, v) => data.set(k, String(v)) };
};

test('each tracklist layout has its own resizable columns', () => {
  const playlist = { compact: true, album: true, added: true, plays: false };
  assert.equal(layoutKey(playlist), 'compact+album+added');
  assert.deepEqual(shownColumns(playlist), ['title', 'artist', 'album', 'added']);
  assert.deepEqual(shownColumns({ compact: false, album: false, added: false, plays: true }), ['title', 'plays']);
  assert.equal(userCols(['title', 'plays'], { title: 0.75, plays: 0.25 }), '40px minmax(0, 0.75fr) minmax(0, 0.25fr) 32px var(--dur-col, 48px) 32px');
  assert.equal(userCols(['title', 'plays'], { title: 1 }), '');
});

test('dragging a border resizes only the two columns beside it', () => {
  const columns = ['title', 'artist', 'album', 'added'];
  const px = { title: 400, artist: 200, album: 200, added: 200 };
  const shares = moveBorder(columns, px, 2, -150);
  const width = (c) => Math.round(shares[c] * 1000);
  assert.deepEqual([width('title'), width('artist'), width('album'), width('added')], [400, 64, 336, 200]);
  const back = moveBorder(columns, px, 1, -1000);
  assert.deepEqual([Math.round(back.title * 1000), Math.round(back.artist * 1000)], [120, 480]);
});

test('widths are kept per layout and can be reset', () => {
  const storage = memory();
  saveWidths('list+plays', { title: 0.7, plays: 0.3 }, storage);
  saveWidths('compact+album', { title: 0.5, artist: 0.25, album: 0.25 }, storage);
  assert.deepEqual(loadWidths('list+plays', storage), { title: 0.7, plays: 0.3 });
  saveWidths('list+plays', null, storage);
  assert.equal(loadWidths('list+plays', storage), null);
  assert.deepEqual(loadWidths('compact+album', storage), { title: 0.5, artist: 0.25, album: 0.25 });
});

test('hidden columns are kept per layout and only known ones count', () => {
  const storage = memory();
  let hidden = toggleHidden([], 'plays');
  hidden = toggleHidden(hidden, 'duration');
  assert.deepEqual(hidden, ['plays', 'duration']);
  saveHidden('list+plays', hidden, storage);
  assert.deepEqual(loadHidden('list+plays', storage), ['plays', 'duration']);
  assert.deepEqual(toggleHidden(hidden, 'plays'), ['duration']);
  storage.setItem('kaikku_tracklist_hidden', JSON.stringify({ x: ['title', 'album'] }));
  assert.deepEqual(loadHidden('x', storage), ['album']);
  saveHidden('x', [], storage);
  assert.deepEqual(loadHidden('x', storage), []);
});
