import { test } from 'node:test';
import assert from 'node:assert/strict';
import { tierlistModel, wrapLines, chipRows, tierHeight, labelSize } from '../src/lib/tierlist/render.js';
import { newDraft, place, setScore, sharesOneCover } from '../src/lib/tierlist/model.js';

const measure = (s) => [...s].length;

const COVER = `/api/img/cover/${'a'.repeat(32)}/1000x1000-000000-80-0-0.jpg`;
const track = (id, extra = {}) => ({ id, kind: 'track', title: `Song ${id}`, artist: 'A', year: 2021, coverUrl: COVER, ...extra });

test('wrapLines fills lines word by word and ellipsizes the last one', () => {
  assert.deepEqual(wrapLines('one two three', 7, measure, 2), ['one two', 'three']);
  assert.deepEqual(wrapLines('one two three four', 7, measure, 2), ['one two', 'three…']);
  assert.deepEqual(wrapLines('abcdefghij', 4, measure, 3), ['abcd', 'efgh', 'ij']);
  assert.deepEqual(wrapLines('', 5, measure, 2), []);
});

test('chipRows wraps chips that do not fit', () => {
  const rows = chipRows([10, 10, 10, 30], 25, 2);
  assert.deepEqual(
    rows.map((r) => r.map((c) => `${c.i}@${c.x}`)),
    [['0@0', '1@12'], ['2@0'], ['3@0']],
  );
  assert.equal(rows[2][0].width, 25);
});

test('tier height grows with rows and keeps a minimum', () => {
  assert.equal(tierHeight(0, false), tierHeight(0, true));
  assert.ok(tierHeight(5, false) > tierHeight(4, false));
  assert.equal(tierHeight(1, false), tierHeight(4, false));
  assert.ok(tierHeight(3, true, 2) > tierHeight(3, true, 1));
});

test('picture model keeps tier order and drops unrated items', () => {
  let d = newDraft({ source: { kind: 'artist' }, title: 'T', system: 'letters', items: [track('1'), track('2', { coverUrl: '' }), track('3')] });
  d = place(d, '2', d.tiers[0].id);
  d = place(d, '1', d.tiers[0].id);
  const m = tierlistModel(d, { username: 'ann', lang: 'en' });
  assert.equal(m.username, '@ann');
  assert.equal(m.scores, false);
  assert.deepEqual(m.tiers[0].items.map((i) => i.title), ['Song 2', 'Song 1']);
  assert.equal(m.tiers[0].items[0].image, null);
  assert.match(m.tiers[0].items[1].image, /\/200x200-/);
  assert.equal(m.tiers[0].items[1].sub, 'A • 2021');
  assert.equal(m.tiers.flatMap((t) => t.items).length, 2);
  assert.equal(m.textOnly, false);
});

test('picture model ranks scores and hides the year for one release', () => {
  let d = newDraft({ source: { kind: 'album' }, title: 'T', system: 'scores', items: [track('1'), track('2'), track('3')] });
  d = setScore(d, '1', 6);
  d = setScore(d, '3', 9);
  const m = tierlistModel(d, { lang: 'en' });
  assert.equal(m.username, '');
  assert.equal(m.scores, true);
  assert.equal(m.textOnly, true);
  assert.deepEqual(m.ranked.map((i) => `${i.title}:${i.score}`), ['Song 3:9', 'Song 1:6']);
  assert.equal(m.ranked[0].sub, 'A');
});

test('releases show their type in the picture', () => {
  const d = setScore(newDraft({ source: { kind: 'artist' }, title: 'T', system: 'scores', items: [{ id: '9', kind: 'release', title: 'LP', recordType: 'ep', year: 2020, coverUrl: '' }] }), '9', 10);
  assert.equal(tierlistModel(d, { lang: 'en' }).ranked[0].sub, 'EP • 2020');
});

test('one shared cover means text tiles', () => {
  assert.equal(sharesOneCover([track('1'), track('2')]), true);
  assert.equal(sharesOneCover([track('1'), track('2', { coverUrl: 'x' })]), false);
  assert.equal(sharesOneCover([track('1')]), false);
});

test('tier label shrinks until its longest word fits', () => {
  const at = (px) => (s) => [...s].length * px * 0.8;
  assert.equal(labelSize('S', at), 18);
  assert.equal(labelSize('GOAT', at), 14);
  assert.equal(labelSize('Шедевры', at), 7.5);
  assert.equal(labelSize('Очень хорошо', at), 9);
  assert.equal(labelSize('Неподражаемыйшедевр', at), 6);
});
