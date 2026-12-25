import { api } from './api.js';
import { partsOf } from './partsOf.js';

const BATCH = 20;
const TRIES = 3;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export async function insist(ask, stopped) {
  for (let attempt = 0; attempt < TRIES && !stopped(); attempt++) {
    if (attempt) await pause(3000 * attempt);
    try {
      const answer = await ask();
      if (answer) return answer;
    } catch {
    }
  }
  return null;
}

export const isUnchecked = (match) => match === undefined;

export async function matchSongs(songs, known, { stopped, onProgress }) {
  const matches = songs.map((_, i) => known[i]);
  const unchecked = [...songs.keys()].filter((i) => isUnchecked(matches[i]));
  let done = songs.length - unchecked.length;
  onProgress(done);
  for (const part of partsOf(unchecked, BATCH)) {
    let left = part;
    await insist(async () => {
      const asked = left;
      const answer = await api.importMatch(asked.map((i) => songs[i]));
      const failed = new Set(answer.failed);
      asked.forEach((i, k) => !failed.has(k) && (matches[i] = answer.matches[k]));
      left = asked.filter((_, k) => failed.has(k));
      return !left.length;
    }, stopped);
    if (stopped()) break;
    onProgress((done += part.length));
  }
  return matches;
}
