import { test } from 'node:test';
import assert from 'node:assert/strict';
import { messages } from '../src/lib/i18n.js';
import { countryName, factLabels, lifeDate } from '../src/lib/artistFacts.js';

const texts = (labels) => labels.map((l) => l.text);
const tr = (lang) => (key, vars = {}) => messages[lang][key].replace(/\{(\w+)\}/g, (_, k) => vars[k]);

test('life dates keep the precision MusicBrainz gives', () => {
  assert.equal(lifeDate('2000-05-16', 'ru'), '16 мая 2000');
  assert.equal(lifeDate('2000-05-16', 'en'), 'May 16, 2000');
  assert.equal(lifeDate('1990-05', 'ru'), 'май 1990');
  assert.equal(lifeDate('1991', 'en'), '1991');
});

test('country names follow the interface language', () => {
  assert.equal(countryName('AU', 'ru'), 'Австралия');
  assert.equal(countryName('AU', 'en'), 'Australia');
});

test('a person shows where they come from and when they were born', () => {
  const facts = { kind: 'person', country: 'AU', place: 'Сидней', began: '2000-05-16' };
  assert.deepEqual(factLabels(facts, 'ru', tr('ru')), [
    { icon: 'place', text: 'Сидней, Австралия' },
    { icon: 'date', text: 'род. 16 мая 2000' },
  ]);
  assert.deepEqual(texts(factLabels({ ...facts, place: 'Sydney', ended: '2020' }, 'en', tr('en'))), ['Sydney, Australia', 'born May 16, 2000', 'died 2020']);
});

test('a group shows its years', () => {
  assert.deepEqual(texts(factLabels({ kind: 'group', country: 'GB', began: '1991' }, 'en', tr('en'))), ['United Kingdom', 'since 1991']);
  assert.deepEqual(texts(factLabels({ kind: 'group', began: '1991-02', ended: '2010-03-01' }, 'ru', tr('ru'))), ['1991–2010']);
  assert.deepEqual(texts(factLabels({ ended: '2010' }, 'ru', tr('ru'))), ['до 2010']);
});

test('nothing known shows nothing', () => {
  assert.deepEqual(factLabels(null, 'ru', tr('ru')), []);
  assert.deepEqual(factLabels({}, 'ru', tr('ru')), []);
});
