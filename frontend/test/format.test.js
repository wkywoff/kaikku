import { test } from 'node:test';
import assert from 'node:assert/strict';
import { messages } from '../src/lib/i18n.js';
import {
  isOut,
  upcomingDate,
  upcomingDay,
  albumArtists,
  plural,
  tracksCount,
  releasesCount,
  longDuration,
  year,
  dayMonth,
  shortDate,
  compactNumber,
  fansLabel,
  listenersLabel,
  followersLabel,
  artistReach,
  recordCategory,
  recordTypeLabel,
  tooManyAttempts,
  wrappedSeasonYear,
  wrappedYearChoices,
} from '../src/lib/format.js';

test('russian plurals', () => {
  const forms = ['трек', 'трека', 'треков'];
  const cases = { 1: 'трек', 2: 'трека', 4: 'трека', 5: 'треков', 11: 'треков', 12: 'треков', 14: 'треков', 21: 'трек', 22: 'трека', 25: 'треков', 101: 'трек', 111: 'треков' };
  for (const [n, want] of Object.entries(cases)) assert.equal(plural(Number(n), forms), want, n);
  assert.equal(tracksCount(13), '13 треков');
  assert.equal(releasesCount(1), '1 релиз');
  assert.equal(releasesCount(3), '3 релиза');
  assert.equal(releasesCount(11), '11 релизов');
});

test('too many attempts says how long to wait', () => {
  assert.equal(tooManyAttempts(45, 'en'), 'Too many failed attempts. Try again in 45 s.');
  assert.equal(tooManyAttempts(61, 'ru'), 'Слишком много неудачных попыток. Попробуйте снова через 2 мин.');
  assert.equal(tooManyAttempts(0, 'en'), 'Too many failed attempts. Try again later.');
});

test('album duration', () => {
  assert.equal(longDuration(4464), '1 ч 14 мин');
  assert.equal(longDuration(2232), '37 мин 12 сек');
});

test('album artists: every contributor of a joint release, else the main artist', () => {
  const joint = { artist_name: 'Left', contributors: [{ id: '30', name: 'Left' }, { id: '31', name: 'Right' }] };
  assert.equal(albumArtists(joint), 'Left, Right');
  assert.equal(albumArtists({ artist_name: 'Solo' }), 'Solo');
  assert.equal(albumArtists({ artist_name: 'Solo', contributors: [] }), 'Solo');
  assert.equal(albumArtists({}), '');
});

test('year ignores Deezer placeholder dates', () => {
  assert.equal(year('2013-05-17'), '2013');
  assert.equal(year('0000-00-00'), '');
  assert.equal(year(undefined), '');
});

test('announced release: one moment for everyone shows its time, local midnight only the day', () => {
  const now = new Date(2026, 11, 23);
  const evening = { release_at: new Date(2026, 11, 24, 23, 0).toISOString() };
  assert.equal(upcomingDate(evening, 'ru', now), '24 декабря, 23:00');
  assert.equal(upcomingDate(evening, 'en', now).replace(/\s/g, ' '), 'December 24, 11:00 PM');
  assert.equal(upcomingDay(evening), '2026-12-24');
  assert.equal(isOut(evening, now), false);
  assert.equal(isOut(evening, new Date(2026, 11, 24, 23, 0)), true);

  const moscowMidnight = { ...evening, day: '2026-12-25' };
  assert.equal(upcomingDay(moscowMidnight), '2026-12-25');
  assert.equal(upcomingDate(moscowMidnight, 'ru', now), '24 декабря, 23:00');

  const midnight = { release_at: '2027-01-21T16:00:00Z', local_day: '2027-01-22' };
  assert.equal(upcomingDate(midnight, 'en', now), 'January 22, 2027');
  assert.match(upcomingDate(midnight, 'ru', now), /^22 января 2027/);
  assert.equal(upcomingDay(midnight), '2027-01-22');
  assert.equal(isOut(midnight, new Date(2027, 0, 21, 23, 59)), false);
  assert.equal(isOut(midnight, new Date(2027, 0, 22)), true);
});

test('release day without the year, date a song was added', () => {
  assert.equal(dayMonth('2026-10-30'), '30 октября');
  assert.equal(dayMonth('2026-10-30', 'en'), 'October 30');
  assert.equal(dayMonth('0000-00-00'), '');
  assert.equal(dayMonth(undefined), '');
  assert.match(shortDate('2026-08-14T12:00:00Z'), /^14 авг\. 2026/);
  assert.equal(shortDate('2026-08-14T12:00:00Z', 'en'), 'Aug 14, 2026');
  assert.equal(shortDate(null), '');
});

test('compact numbers and fans', () => {
  assert.equal(compactNumber(5219978), '5,2 млн');
  assert.equal(compactNumber(2000000), '2 млн');
  assert.equal(compactNumber(886377), '886 тыс.');
  assert.equal(fansLabel(3), '3 поклонника на Deezer');
  assert.equal(fansLabel(0), '');
  assert.equal(listenersLabel(20477), '20 тыс. слушателей за месяц на Spotify');
  assert.equal(listenersLabel(1), '1 слушатель за месяц на Spotify');
  assert.equal(followersLabel(27962), '28 тыс. подписчиков на Spotify');
  assert.equal(followersLabel(3), '3 подписчика на Spotify');
});

test('an artist shows Spotify listeners when known, Deezer fans otherwise', () => {
  assert.equal(artistReach({ fans: 618, listeners: 20477 }), '20 тыс. слушателей за месяц на Spotify');
  assert.equal(artistReach({ fans: 618 }), '618 поклонников на Deezer');
  assert.equal(artistReach({}), '');
  assert.equal(artistReach(null), '');
});

test('release categories for filters', () => {
  assert.equal(recordCategory('compile'), 'album');
  assert.equal(recordCategory('ep'), 'ep');
  assert.equal(recordCategory('single'), 'single');
  assert.equal(recordCategory(undefined), 'album');
  assert.equal(recordTypeLabel('single'), 'Сингл');
});

test('english formatting', () => {
  assert.equal(tracksCount(1, 'en'), '1 song');
  assert.equal(tracksCount(13, 'en'), '13 songs');
  assert.equal(releasesCount(1, 'en'), '1 release');
  assert.equal(releasesCount(2, 'en'), '2 releases');
  assert.equal(longDuration(4464, 'en'), '1 hr 14 min');
  assert.equal(compactNumber(5219978, 'en'), '5.2M');
  assert.equal(fansLabel(886377, 'en'), '886K fans on Deezer');
  assert.equal(listenersLabel(46773588, 'en'), '46.8M monthly listeners on Spotify');
  assert.equal(followersLabel(1, 'en'), '1 follower on Spotify');
  assert.equal(recordTypeLabel('single', 'en'), 'Single');
});

test('every russian string has an english translation and vice versa', () => {
  const ru = Object.keys(messages.ru).sort();
  const en = Object.keys(messages.en).sort();
  assert.deepEqual(ru.filter((k) => !en.includes(k)), [], 'нет перевода на английский');
  assert.deepEqual(en.filter((k) => !ru.includes(k)), [], 'лишние английские ключи');
});

test('wrappedSeasonYear: Wrapped on the home page only from 1 December to 15 January', () => {
  assert.equal(wrappedSeasonYear(new Date(2026, 10, 30)), null);
  assert.equal(wrappedSeasonYear(new Date(2026, 11, 1)), 2026);
  assert.equal(wrappedSeasonYear(new Date(2026, 11, 31, 23, 59)), 2026);
  assert.equal(wrappedSeasonYear(new Date(2027, 0, 1)), 2026);
  assert.equal(wrappedSeasonYear(new Date(2027, 0, 15, 22)), 2026);
  assert.equal(wrappedSeasonYear(new Date(2027, 0, 16)), null);
  assert.equal(wrappedSeasonYear(new Date(2026, 6, 10)), null);
});

test('wrappedYearChoices: the shown year is offered even without plays', () => {
  assert.deepEqual(wrappedYearChoices([2026], 2027), [2026, 2027]);
  assert.deepEqual(wrappedYearChoices([2025, 2026], 2026), [2025, 2026]);
  assert.deepEqual(wrappedYearChoices([2026], 2025), [2025, 2026]);
  assert.deepEqual(wrappedYearChoices([], 2026), [2026]);
});

test('fullNumber spells out play counts in the reader’s format', async () => {
  const { fullNumber } = await import('../src/lib/format.js');
  assert.equal(fullNumber(1436388, 'en'), '1,436,388');
  assert.equal(fullNumber(1436388, 'ru').replace(/\s/g, ' '), '1 436 388');
  assert.equal(fullNumber(0, 'en'), '');
});
