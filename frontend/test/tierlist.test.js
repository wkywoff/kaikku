import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  defaultTiers,
  newDraft,
  place,
  unplace,
  tierOf,
  unplaced,
  updateTier,
  addTier,
  removeTier,
  moveTier,
  setScore,
  ranked,
  ratedCount,
  releaseYears,
  filterReleases,
  dedupeTracks,
  trackKey,
  loadDraft,
  saveDraft,
  clearDraft,
} from '../src/lib/tierlist/model.js';

const items = (...ids) => ids.map((id) => ({ id, title: id }));
const labels = (draft) => draft.tiers.map((t) => t.label).join('');
const contents = (draft) => draft.tiers.map((t) => t.items.join('')).join('|');

function memoryStore() {
  const data = new Map();
  return {
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, String(v)),
    removeItem: (k) => data.delete(k),
  };
}

test('presets give letter, number and score systems', () => {
  assert.equal(defaultTiers('letters').map((t) => t.label).join(''), 'SABCDF');
  assert.equal(defaultTiers('numbers').map((t) => t.label).join(''), '54321');
  assert.deepEqual(defaultTiers('scores'), []);
  const ids = defaultTiers('letters').map((t) => t.id);
  assert.equal(new Set(ids).size, ids.length);
});

test('placing moves an item between tiers and keeps order', () => {
  let d = newDraft({ source: {}, title: 'x', system: 'numbers', items: items('a', 'b', 'c') });
  const [five, four] = d.tiers;
  d = place(d, 'a', five.id);
  d = place(d, 'b', five.id);
  d = place(d, 'c', five.id, 'a');
  assert.equal(contents(d), 'cab||||');
  d = place(d, 'a', four.id);
  assert.equal(contents(d), 'cb|a|||');
  assert.equal(tierOf(d, 'a').id, four.id);
  assert.deepEqual(unplaced(d), []);
  d = unplace(d, 'c');
  assert.deepEqual(unplaced(d).map((i) => i.id), ['c']);
  assert.equal(tierOf(d, 'c'), null);
});

test('tiers can be renamed, added, moved and removed', () => {
  let d = newDraft({ source: {}, title: 'x', system: 'letters', items: items('a') });
  const s = d.tiers[0];
  d = updateTier(d, s.id, { label: 'GOAT' });
  d = addTier(d, s.id, true);
  assert.equal(labels(d), 'GOAT?ABCDF');
  assert.ok(!defaultTiers('letters').some((t) => t.color === d.tiers[1].color));
  d = moveTier(d, s.id, 1);
  assert.equal(labels(d), '?GOATABCDF');
  assert.equal(moveTier(d, d.tiers[0].id, -1), d);
  d = place(d, 'a', s.id);
  d = removeTier(d, s.id);
  assert.equal(labels(d), '?ABCDF');
  assert.deepEqual(unplaced(d).map((i) => i.id), ['a']);
});

test('scores rank items, ties keep the original order', () => {
  let d = newDraft({ source: {}, title: 'x', system: 'scores', items: items('a', 'b', 'c', 'd') });
  d = setScore(d, 'a', 7);
  d = setScore(d, 'b', 9);
  d = setScore(d, 'c', 7);
  d = setScore(d, 'd', 11);
  assert.deepEqual(ranked(d).map((i) => `${i.id}${i.score}`), ['b9', 'a7', 'c7']);
  assert.equal(ratedCount(d), 3);
  d = setScore(d, 'b', null);
  assert.deepEqual(ranked(d).map((i) => i.id), ['a', 'c']);
});

test('rated count for tiers counts placed items', () => {
  let d = newDraft({ source: {}, title: 'x', system: 'letters', items: items('a', 'b') });
  assert.equal(ratedCount(d), 0);
  d = place(d, 'b', d.tiers[2].id);
  assert.equal(ratedCount(d), 1);
});

test('release years and filters', () => {
  const albums = [
    { id: 1, release_date: '2021-05-01', record_type: 'album' },
    { id: 2, release_date: '2019-01-01', record_type: 'single' },
    { id: 3, release_date: '2021-01-10', record_type: 'ep' },
    { id: 4, release_date: '', record_type: 'compile' },
  ];
  assert.deepEqual(releaseYears(albums), [2021, 2019]);
  assert.deepEqual(filterReleases(albums, { year: 2021 }).map((a) => a.id), [3, 1]);
  const category = (t) => (t === 'single' || t === 'ep' ? t : 'album');
  assert.deepEqual(filterReleases(albums, { types: ['album'] }, category).map((a) => a.id), [4, 1]);
  assert.deepEqual(filterReleases(albums, {}).map((a) => a.id), [4, 2, 3, 1]);
});

test('track key ignores featured artists and case', () => {
  assert.equal(trackKey('Song (feat. Someone)'), trackKey('song'));
  assert.equal(trackKey('Song [ft. A & B]'), 'song');
  assert.notEqual(trackKey('Song (Live)'), trackKey('Song'));
});

test('dedupe keeps the first release of a song', () => {
  const tracks = [
    { id: '1', title: 'Hit', isrc: 'X1', durationMs: 200000 },
    { id: '2', title: 'Hit', isrc: 'X1', durationMs: 200000 },
    { id: '3', title: 'Hit (feat. Guest)', isrc: 'X2', durationMs: 201000 },
    { id: '4', title: 'Intro', isrc: '', durationMs: 60000 },
    { id: '5', title: 'Intro', isrc: '', durationMs: 95000 },
    { id: '6', title: 'Other', isrc: 'X1', durationMs: 180000 },
    { id: '7', title: 'Hit (Live)', isrc: 'L1', durationMs: 240000 },
  ];
  assert.deepEqual(dedupeTracks(tracks).map((t) => t.id), ['1', '4', '5', '7']);
});

test('draft survives a reload and rejects junk', () => {
  const store = memoryStore();
  assert.equal(loadDraft(store), null);
  let d = newDraft({ source: { kind: 'album', id: '1' }, title: 'x', system: 'letters', items: items('a') });
  d = place(d, 'a', d.tiers[0].id);
  assert.ok(saveDraft(d, store));
  assert.deepEqual(loadDraft(store), d);
  clearDraft(store);
  assert.equal(loadDraft(store), null);
  store.setItem('kaikku_tierlist', '{broken');
  assert.equal(loadDraft(store), null);
  store.setItem('kaikku_tierlist', JSON.stringify({ ...d, system: 'stars' }));
  assert.equal(loadDraft(store), null);
});

test('saving reports a full storage', () => {
  const full = { setItem: () => { throw new Error('QuotaExceededError'); } };
  assert.equal(saveDraft({ v: 1 }, full), false);
});
