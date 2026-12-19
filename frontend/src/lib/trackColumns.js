const STORAGE_KEY = 'kaikku_tracklist_columns';

export const RESIZABLE = ['artist', 'album', 'plays'];
export const MIN_COLUMN = 64;
export const MAX_COLUMN = 640;

export const clampColumn = (px) => Math.round(Math.min(MAX_COLUMN, Math.max(MIN_COLUMN, px)));

export function layoutKey({ compact, album, plays }) {
  return [compact ? 'compact' : 'list', album && 'album', plays && 'plays'].filter(Boolean).join('+');
}

export function shownColumns({ compact, album, plays }) {
  return RESIZABLE.filter((c) => (c === 'artist' ? compact : c === 'album' ? album : plays));
}

export function userCols(columns, widths) {
  if (!columns.length || !columns.every((c) => widths?.[c] > 0)) return '';
  return ['40px', 'minmax(0, 1fr)', ...columns.map((c) => `${clampColumn(widths[c])}px`), '32px', '48px', '32px'].join(' ');
}

function readAll(storage) {
  try {
    return JSON.parse(storage.getItem(STORAGE_KEY) || '{}') || {};
  } catch {
    return {};
  }
}

export function loadWidths(key, storage = globalThis.localStorage) {
  return readAll(storage)[key] || null;
}

export function saveWidths(key, widths, storage = globalThis.localStorage) {
  const all = readAll(storage);
  if (widths) all[key] = widths;
  else delete all[key];
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(all));
  } catch {
  }
}
