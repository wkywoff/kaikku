import { api } from '../api.js';
import { LRU } from '../lru.js';
import { changesOf, followedIds, likedIds } from './collection.js';

const FRESH_MS = 10 * 60000;
const UNSURE_MS = 10000;

const shelves = {
  mixes: { ask: api.mixes, madeFrom: likedIds },
  releases: { ask: api.newReleases, madeFrom: followedIds },
  suggestions: { ask: api.suggestions, madeFrom: followedIds },
};
const kept = new LRU(Object.keys(shelves).length);

export function loadShelf(name) {
  const { ask, madeFrom } = shelves[name];
  const changes = changesOf(madeFrom);
  const last = kept.get(name);
  if (last && last.changes === changes && Date.now() - last.askedAt < (last.complete ? FRESH_MS : UNSURE_MS)) return last.answer;
  const mine = { askedAt: Date.now(), changes, complete: false, answer: ask() };
  kept.set(name, mine);
  mine.answer.then(
    ({ incomplete }) => (mine.complete = !incomplete),
    () => kept.get(name) === mine && kept.delete(name),
  );
  return mine.answer;
}
