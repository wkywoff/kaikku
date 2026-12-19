import { test } from 'node:test';
import assert from 'node:assert/strict';
import { layoutKey, shownColumns, userCols, loadWidths, saveWidths, clampColumn } from '../src/lib/trackColumns.js';

const memory = () => {
  const data = new Map();
  return { getItem: (k) => data.get(k) ?? null, setItem: (k, v) => data.set(k, String(v)) };
};

test('each tracklist layout keeps its own column widths', () => {
  const list = { compact: false, album: false, plays: true };
  const compact = { compact: true, album: true, plays: true };
  assert.equal(layoutKey(list), 'list+plays');
  assert.deepEqual(shownColumns(list), ['plays']);
  assert.deepEqual(shownColumns(compact), ['artist', 'album', 'plays']);
  assert.equal(userCols(['plays'], { plays: 150 }), '40px minmax(0, 1fr) 150px 32px 48px 32px');
  assert.equal(userCols(['artist', 'plays'], { plays: 150 }), '');
  assert.equal(userCols(['plays'], { plays: 9999 }), '40px minmax(0, 1fr) 640px 32px 48px 32px');
  assert.equal(clampColumn(10), 64);

  const storage = memory();
  saveWidths('list+plays', { plays: 200 }, storage);
  saveWidths('compact+album+plays', { artist: 180, album: 220, plays: 120 }, storage);
  assert.deepEqual(loadWidths('list+plays', storage), { plays: 200 });
  saveWidths('list+plays', null, storage);
  assert.equal(loadWidths('list+plays', storage), null);
  assert.deepEqual(loadWidths('compact+album+plays', storage), { artist: 180, album: 220, plays: 120 });
});
