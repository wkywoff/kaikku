import { translate } from './i18n.js';

export function recordTypeLabel(type, lang = 'ru') {
  return translate(lang, `type.${['album', 'ep', 'single', 'compile'].includes(type) ? type : 'album'}`);
}

export function albumArtists(album) {
  return album.contributors?.length ? album.contributors.map((a) => a.name).join(', ') : album.artist_name || '';
}

export function recordCategory(type) {
  if (type === 'ep') return 'ep';
  if (type === 'single') return 'single';
  return 'album';
}

export function plural(n, [one, few, many]) {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return one;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return few;
  return many;
}

export function tracksCount(n, lang = 'ru') {
  if (lang === 'en') return `${n} ${n === 1 ? 'song' : 'songs'}`;
  return `${n} ${plural(n, ['трек', 'трека', 'треков'])}`;
}

export function releasesCount(n, lang = 'ru') {
  if (lang === 'en') return `${n} ${n === 1 ? 'release' : 'releases'}`;
  return `${n} ${plural(n, ['релиз', 'релиза', 'релизов'])}`;
}

export function longDuration(totalSec, lang = 'ru') {
  const s = Math.round(totalSec || 0);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const [hr, min, sec] = lang === 'en' ? ['hr', 'min', 'sec'] : ['ч', 'мин', 'сек'];
  if (h > 0) return `${h} ${hr} ${m} ${min}`;
  return `${m} ${min} ${s % 60} ${sec}`;
}

export function tooManyAttempts(seconds, lang = 'ru') {
  if (!seconds) return translate(lang, 'login.tooManyLater');
  const wait = seconds < 60 ? translate(lang, 'login.seconds', { n: seconds }) : translate(lang, 'login.minutes', { n: Math.ceil(seconds / 60) });
  return translate(lang, 'login.tooMany', { wait });
}

export function year(date) {
  return date && /^\d{4}/.test(date) && !date.startsWith('0000') ? date.slice(0, 4) : '';
}

export function compactNumber(n, lang = 'ru') {
  if (lang === 'en') {
    if (n >= 1e6) return `${(n / 1e6).toFixed(1).replace('.0', '')}M`;
    if (n >= 1e3) return `${Math.round(n / 1e3)}K`;
    return String(n);
  }
  if (n >= 1e6) return `${(n / 1e6).toFixed(1).replace('.0', '').replace('.', ',')} млн`;
  if (n >= 1e3) return `${Math.round(n / 1e3)} тыс.`;
  return String(n);
}

export function fansLabel(n, lang = 'ru') {
  if (!n) return '';
  if (lang === 'en') return `${compactNumber(n, lang)} ${n === 1 ? 'fan' : 'fans'} on Deezer`;
  const word = n >= 1e3 ? 'поклонников' : plural(n, ['поклонник', 'поклонника', 'поклонников']);
  return `${compactNumber(n, lang)} ${word} на Deezer`;
}

export function listenersLabel(n, lang = 'ru') {
  if (!n) return '';
  if (lang === 'en') return `${compactNumber(n, lang)} monthly ${n === 1 ? 'listener' : 'listeners'} on Spotify`;
  const word = n >= 1e3 ? 'слушателей' : plural(n, ['слушатель', 'слушателя', 'слушателей']);
  return `${compactNumber(n, lang)} ${word} за месяц на Spotify`;
}

export function followersLabel(n, lang = 'ru') {
  if (!n) return '';
  if (lang === 'en') return `${compactNumber(n, lang)} ${n === 1 ? 'follower' : 'followers'} on Spotify`;
  const word = n >= 1e3 ? 'подписчиков' : plural(n, ['подписчик', 'подписчика', 'подписчиков']);
  return `${compactNumber(n, lang)} ${word} на Spotify`;
}

export function artistReach(artist, lang = 'ru') {
  return listenersLabel(artist?.listeners, lang) || fansLabel(artist?.fans, lang);
}

const locale = (lang) => (lang === 'en' ? 'en-US' : 'ru-RU');

export function fullNumber(n, lang = 'ru') {
  return n ? new Intl.NumberFormat(locale(lang)).format(n) : '';
}

export function longDate(date, lang = 'ru') {
  if (!year(date)) return '';
  const d = new Date(`${date}T00:00:00`);
  return d.toLocaleDateString(locale(lang), { day: 'numeric', month: 'long', year: 'numeric' });
}

export function dayMonth(date, lang = 'ru') {
  if (!year(date)) return '';
  return new Date(`${date}T00:00:00`).toLocaleDateString(locale(lang), { day: 'numeric', month: 'long' });
}

export function shortDate(time, lang = 'ru') {
  if (!time) return '';
  return new Date(time).toLocaleDateString(locale(lang), { day: 'numeric', month: 'short', year: 'numeric' });
}

const upcomingMoment = (release) => new Date(release.local_day ? `${release.local_day}T00:00:00` : release.release_at);

export function isOut(release, now = new Date()) {
  return upcomingMoment(release) <= now;
}

export function upcomingDay(release) {
  if (release.day) return release.day;
  const d = upcomingMoment(release);
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

export function upcomingDate(release, lang = 'ru', now = new Date()) {
  const d = upcomingMoment(release);
  const thisYear = d.getFullYear() === now.getFullYear();
  const day = d.toLocaleDateString(locale(lang), { day: 'numeric', month: 'long', ...(thisYear ? {} : { year: 'numeric' }) });
  if (release.local_day) return day;
  return `${day}, ${d.toLocaleTimeString(locale(lang), { hour: 'numeric', minute: '2-digit' })}`;
}

export function wrappedSeasonYear(now = new Date()) {
  const y = now.getFullYear();
  if (now.getMonth() === 11) return y;
  if (now.getMonth() === 0 && now.getDate() <= 15) return y - 1;
  return null;
}

export function wrappedYearChoices(years, shown) {
  return [...new Set([...years, shown])].sort((a, b) => a - b);
}
