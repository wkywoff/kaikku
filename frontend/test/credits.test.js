import { test } from 'node:test';
import assert from 'node:assert/strict';
import { groupCredits, roleKey, groupKey } from '../src/lib/credits.js';
import { messages } from '../src/lib/i18n.js';

test('groupCredits keeps Spotify order and merges a person’s roles', () => {
  const groups = groupCredits([
    { name: 'dekma', role: 'Main Artist', group: 'Artist', artist_id: '178235297' },
    { name: 'Данила Синяткин', role: 'Composer', group: 'Composition & Lyrics' },
    { name: 'Данила Синяткин', role: 'Lyricist', group: 'Composition & Lyrics' },
    { name: 'dekma', role: 'Studio Producer', group: 'Production & Engineering', artist_id: '178235297' },
  ]);
  assert.deepEqual(
    groups.map((g) => [g.name, g.people.map((p) => `${p.name}:${p.roles.join('+')}:${p.artistId || ''}`)]),
    [
      ['Artist', ['dekma:Main Artist:178235297']],
      ['Composition & Lyrics', ['Данила Синяткин:Composer+Lyricist:']],
      ['Production & Engineering', ['dekma:Studio Producer:178235297']],
    ],
  );
  assert.deepEqual(groupCredits(undefined), []);
});

test('every translated credit role and group exists in both languages', () => {
  const keys = ['Main Artist', 'Composer', 'Lyricist', 'Producer', 'Studio Producer', 'Mixing Engineer', 'Programmer'].map(roleKey);
  keys.push(...['Artist', 'Composition & Lyrics', 'Production & Engineering', 'Performers'].map(groupKey));
  for (const key of keys) {
    assert.ok(messages.ru[key] && messages.en[key], key);
  }
  assert.equal(roleKey('Concert Master'), null);
});
