import { api } from './api.js';
import { LRU } from './lru.js';

const MISSING_MS = 10 * 60000;

const kept = new LRU(30);

export const forgetLyrics = (id) => kept.delete(id);

export function fetchLyrics(id) {
  const last = kept.get(id);
  if (last && !(last.missing && Date.now() - last.answeredAt > MISSING_MS)) return last.answer;
  const mine = { missing: false };
  mine.answer = api.lyrics(id).then(
    ({ lyrics }) => {
      mine.missing = !lyrics?.lines?.length;
      mine.answeredAt = Date.now();
      return lyrics;
    },
    (e) => {
      if (kept.get(id) === mine) kept.delete(id);
      throw e;
    },
  );
  kept.set(id, mine);
  return mine.answer;
}
