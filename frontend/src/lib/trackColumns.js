const STORAGE_KEY = 'kaikku_tracklist_columns';
const HIDDEN_KEY = 'kaikku_tracklist_hidden';

export const OPTIONAL = ['artist', 'album', 'added', 'plays', 'duration'];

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
  return ['40px', ...columns.map((c) => `minmax(0, ${+shares[c].toFixed(4)}fr)`), '32px', 'var(--dur-col, 48px)', '32px'].join(' ');
}

export function toggleHidden(hidden, column) {
  return hidden.includes(column) ? hidden.filter((c) => c !== column) : [...hidden, column];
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

function readAll(storage, name) {
  try {
    return JSON.parse(storage.getItem(name) || '{}') || {};
  } catch {
    return {};
  }
}

function writeOne(storage, name, key, value) {
  const all = readAll(storage, name);
  if (value) all[key] = value;
  else delete all[key];
  try {
    storage.setItem(name, JSON.stringify(all));
  } catch {
  }
}

export function loadWidths(key, storage = globalThis.localStorage) {
  return readAll(storage, STORAGE_KEY)[key] || null;
}

export function saveWidths(key, widths, storage = globalThis.localStorage) {
  writeOne(storage, STORAGE_KEY, key, widths);
}

export function loadHidden(key, storage = globalThis.localStorage) {
  const list = readAll(storage, HIDDEN_KEY)[key];
  return Array.isArray(list) ? list.filter((c) => OPTIONAL.includes(c)) : [];
}

export function saveHidden(key, hidden, storage = globalThis.localStorage) {
  writeOne(storage, HIDDEN_KEY, key, hidden?.length ? hidden : null);
}
