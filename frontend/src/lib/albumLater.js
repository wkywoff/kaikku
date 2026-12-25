import { api } from './api.js';
import { artistsOf } from './rows.js';

const LOOKS = 40;
const OFTEN = 10;

const pauseBefore = (look) => (look === 0 ? 700 : look < OFTEN ? 1500 : 4000);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const withNames = (names) => (row) =>
  names?.[row.deezerId] ? { ...row, artists: artistsOf({ contributors: names[row.deezerId] }), artistsUnsure: false } : row;

const withNumbers = ({ album, rows }, { label, copyright, plays }) => ({
  album: { ...album, label: label || album.label, copyright: copyright || [] },
  rows: rows.map((row) => ({ ...row, plays: plays?.[row.deezerId] || row.plays || 0 })),
});

export async function fillInLater(id, { album, rows, pending }, { stillOpen, apply }) {
  let page = { album, rows };
  let { names, numbers } = pending;
  for (let look = 0; look < LOOKS && (names || numbers); look++) {
    await pause(pauseBefore(look));
    if (!stillOpen()) return;
    let late;
    try {
      late = await api.albumSpotify(id, { names });
    } catch {
      continue;
    }
    if (!stillOpen()) return;
    page = { ...page, rows: page.rows.map(withNames(late.names)) };
    if (numbers && !late.pending) page = withNumbers(page, late);
    names = names && late.names_pending;
    numbers = numbers && late.pending;
    apply(page, late);
  }
}

export async function lateNames(id, stillOpen) {
  let names = {};
  await fillInLater(id, { album: {}, rows: [], pending: { names: true, numbers: false } }, { stillOpen, apply: (_, late) => (names = late.names || names) });
  return names;
}
