import { derived, get, writable } from 'svelte/store';
import { api } from '../api.js';
import { playFrom } from '../library.js';
import { LRU } from '../lru.js';
import { rowFromCollectionTrack } from '../rows.js';
import { collectionLoaded, likedIds, songSuccessors, songsOf } from './collection.js';

const FRESH_MS = 5 * 60000;
const HANGING_MS = 10000;
const ASKED_AT = 'askedAt';

const listed = writable(null);
const freshness = new LRU(1);
let turn = 0;
let shownTurn = 0;
let flight = null;
let known = new Set();

export const likedSongs = derived([listed, likedIds, collectionLoaded], ([rows, ids, loaded]) =>
  rows && loaded ? rows.filter((r) => ids.has(r.deezerId)) : rows,
);

function coversLikes(ids, liked) {
  const successors = get(songSuccessors);
  const songs = songsOf(ids, successors);
  return [...songsOf(liked, successors)].every((song) => songs.has(song));
}

function hasEveryLike() {
  const rows = get(listed);
  return !!rows && coversLikes(rows.map((r) => r.deezerId), get(likedIds));
}

likedIds.subscribe((ids) => {
  if (get(collectionLoaded) && !coversLikes(known, ids)) freshness.clear();
  known = ids;
});

const isFresh = () => Date.now() - (freshness.get(ASKED_AT) || 0) < FRESH_MS;

async function ask(mine) {
  freshness.set(ASKED_AT, Date.now());
  try {
    const { tracks } = await api.likedTracks();
    if (mine < shownTurn) return;
    shownTurn = mine;
    listed.set(tracks.map(rowFromCollectionTrack));
  } catch (e) {
    if (mine === turn) freshness.clear();
    throw e;
  } finally {
    if (mine === turn) flight = null;
  }
}

function refresh() {
  if (!flight || Date.now() - flight.since > HANGING_MS) flight = { since: Date.now(), answer: ask(++turn) };
  return flight.answer;
}

export async function loadLikedSongs() {
  if (flight || !isFresh() || !hasEveryLike()) await refresh();
}

export const playLiked = () =>
  playFrom('liked', '', async () => {
    if (!hasEveryLike()) await refresh();
    return get(likedSongs);
  });
