import { artistRef, discsOf, isLinked, rowFromCatalog, withSeparators } from './uploads.js';

export function unchangedSince(start, now) {
  const before = JSON.parse(start);
  const after = JSON.parse(now);
  return (...fields) => fields.every((f) => JSON.stringify(before[f]) === JSON.stringify(after[f]));
}

export const typedText = (typed, saved) => (typed.trim() === saved ? typed : saved);

function renewRow(row, saved) {
  if (!row) return saved;
  const { key, open, busy } = row;
  return Object.assign(row, saved, { key, open, busy, title: typedText(row.title, saved.title) });
}

export function renewRows(rows, saved, { justIn = () => false, sepKey } = {}) {
  const isNew = (row) => !row.sep && (!row.id || justIn(row));
  const news = rows.filter(isNew);
  const others = saved.filter((s) => !news.some((row) => row.id === s.id));
  const shown = discsOf(rows).filter(({ row }) => !isNew(row));
  const inPlace = shown.length === others.length && shown.every(({ row, disc }, i) => row.id === others[i].id && disc === (others[i].disc || 1));
  const known = new Map(shown.map(({ row }) => [row.id, row]));
  const renewed = others.map((s) => renewRow(known.get(s.id), s));
  if (inPlace) return [...rows];
  const last = rows.findLastIndex((row) => row.sep);
  const openedDisc = last >= 0 && rows.slice(last + 1).every(isNew) ? [rows[last]] : [];
  return [...withSeparators(renewed, sepKey), ...openedDisc, ...news];
}

export async function rowsOfDeezerRelease(tracks, albumId, ownTrack) {
  const rows = tracks.map((tr) => rowFromCatalog(tr, albumId));
  await Promise.all(
    rows
      .filter((row) => !isLinked(row))
      .map(async (row) => {
        const { artists } = await ownTrack(row.id);
        row.artists = artists ? artists.map(artistRef) : null;
      }),
  );
  return rows;
}

const KEPT_TOGETHER = ['title', 'released_at', 'record_type'];

export function changedFields(was, now) {
  const changed = (f) => JSON.stringify(was[f]) !== JSON.stringify(now[f]);
  const kept = KEPT_TOGETHER.some(changed) ? KEPT_TOGETHER : [];
  return Object.fromEntries([...kept, ...['artists', 'tracklist', 'version_of'].filter(changed)].map((f) => [f, now[f]]));
}

export async function saveTypedLyrics(rows, save) {
  for (const row of rows) {
    const { id, lyrics } = row;
    if (!id || lyrics === undefined || lyrics === row.lyricsInitial) continue;
    await save(id, lyrics);
    row.lyricsInitial = lyrics;
  }
}
