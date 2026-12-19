const STORAGE_KEY = 'kaikku_tracklist_columns';

export const MIN_COLUMN = 64;
export const MIN_TITLE = 120;

export function layoutKey({ compact, album, added, plays }) {
  return [compact ? 'compact' : 'list', album && 'album', added && 'added', plays && 'plays'].filter(Boolean).join('+');
}

export function shownColumns({ compact, album, added, plays }) {
  return ['title', compact && 'artist', album && 'album', added && 'added', plays && 'plays'].filter(Boolean);
}

export function userCols(columns, shares) {
  if (columns.length < 2 || !columns.every((c) => shares?.[c] > 0)) return '';
  return ['40px', ...columns.map((c) => `minmax(0, ${+shares[c].toFixed(4)}fr)`), '32px', '48px', '32px'].join(' ');
}

const minOf = (column) => (column === 'title' ? MIN_TITLE : MIN_COLUMN);

export function moveBorder(columns, startPx, index, delta) {
  const px = { ...startPx };
  const left = columns[index - 1];
  const right = columns[index];
  const pair = px[left] + px[right];
  const leftPx = Math.min(pair - minOf(right), Math.max(minOf(left), px[left] + delta));
  px[left] = leftPx;
  px[right] = pair - leftPx;
  const total = columns.reduce((sum, c) => sum + px[c], 0);
  return Object.fromEntries(columns.map((c) => [c, px[c] / total]));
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
