import { derived, writable, get } from 'svelte/store';
import { api } from '../api.js';
import { createLoader } from '../loader.js';
import { outageOver } from '../refresh.js';
import { PART, createSongAdder } from '../songAdder.js';
import { toast } from './toast.js';
import { translate } from '../i18n.js';
import { lang } from './settings.js';
import { syncLikedContext } from '../library.js';

export const likedIds = writable(new Set());
export const songSuccessors = writable({});
export const songsOf = (ids, successors) => new Set([...ids].map((id) => successors[id] || id));
export const likedCount = derived([likedIds, songSuccessors], ([liked, successors]) => songsOf(liked, successors).size);
export const savedAlbumIds = writable(new Set());
export const followedIds = writable(new Set());
export const playlists = writable({ mine: [], others: [] });

const MAX_DOWNLOADED = 200;
const WORKING_MS = 60000;

const tr = (key, vars) => translate(get(lang), key, vars);

let clock = 0;
const states = new Map([likedIds, savedAlbumIds, followedIds].map((store) => [store, { server: new Set(), presses: [], changes: 0 }]));

export const changesOf = (store) => states.get(store).changes;

const sameIds = (a, b) => a.size === b.size && [...a].every((id) => b.has(id));

function show(store) {
  const state = states.get(store);
  const { server, presses } = state;
  const next = new Set(server);
  for (const { ids, on } of presses) {
    for (const id of ids) {
      if (on) next.add(id);
      else next.delete(id);
    }
  }
  if (sameIds(next, get(store))) return;
  if (get(collectionLoaded)) state.changes++;
  store.set(next);
}

function setFromServer(store, found, askedAt) {
  const state = states.get(store);
  state.server = new Set(found);
  state.presses = state.presses.filter(({ savedAt }) => savedAt > askedAt);
  show(store);
}

async function press(store, ids, on, save) {
  const state = states.get(store);
  const mine = { ids, on, savedAt: Infinity };
  state.presses.push(mine);
  show(store);
  try {
    await save();
    mine.savedAt = ++clock;
    state.changes++;
  } catch (e) {
    state.presses = state.presses.filter((each) => each !== mine);
    show(store);
    throw e;
  }
}

const idsLoader = createLoader(
  async (options) => ({ askedAt: ++clock, ...(await api.collection(options)) }),
  ({ askedAt, successors, liked, albums, artists }) => {
    songSuccessors.set(successors || {});
    setFromServer(likedIds, liked, askedAt);
    syncLikedContext(get(likedIds));
    setFromServer(savedAlbumIds, albums, askedAt);
    setFromServer(followedIds, artists || [], askedAt);
  },
  outageOver,
);
const playlistsLoader = createLoader(api.playlists, (found) => playlists.set(found));

export const collectionLoaded = idsLoader.loaded;
export const playlistsLoaded = playlistsLoader.loaded;
export const collectionTried = derived([idsLoader.tried, playlistsLoader.tried], (both) => both.every(Boolean));

export const loadCollection = () => Promise.all([idsLoader.load(), playlistsLoader.load()]);
export const refreshPlaylists = playlistsLoader.reload;

function versionsOf(deezerId) {
  const successors = get(songSuccessors);
  const song = successors[deezerId] || deezerId;
  return [song, ...Object.keys(successors).filter((id) => successors[id] === song)];
}

export async function toggleLike(deezerId) {
  const on = !get(likedIds).has(deezerId);
  try {
    await press(likedIds, versionsOf(deezerId), on, () => (on ? api.like(deezerId) : api.unlike(deezerId)));
    if (!on) syncLikedContext(get(likedIds));
    toast(tr(on ? 'collection.liked' : 'collection.unliked'));
  } catch (e) {
    toast(e.message, 'error');
  }
}

export async function toggleSaveAlbum(deezerId, oldIds = []) {
  const saved = [...new Set([deezerId, ...oldIds])].filter((id) => get(savedAlbumIds).has(id));
  const on = saved.length === 0;
  try {
    await press(savedAlbumIds, on ? [deezerId] : saved, on, () => (on ? api.saveAlbum(deezerId) : Promise.all(saved.map((id) => api.unsaveAlbum(id)))));
    toast(tr(on ? 'collection.albumSaved' : 'collection.albumRemoved'));
  } catch (e) {
    toast(e.message, 'error');
  }
}

export async function toggleFollow(deezerArtistId) {
  const on = !get(followedIds).has(deezerArtistId);
  try {
    await press(followedIds, [deezerArtistId], on, () => (on ? api.follow(deezerArtistId) : api.unfollow(deezerArtistId)));
    toast(tr(on ? 'collection.followed' : 'collection.unfollowed'));
  } catch (e) {
    toast(e.message, 'error');
  }
}

export async function toggleFollowPerson(person) {
  const fresh = await (person.i_follow ? api.unfollowUser(person.id) : api.followUser(person.id));
  refreshPlaylists();
  return fresh;
}

export const addedPartly = (playlist, { added, total }) => tr('collection.addedPartly', { added, total, name: playlist.title });

async function addSongs(playlist, deezerIds, { download = deezerIds.length <= MAX_DOWNLOADED } = {}) {
  const adder = createSongAdder(playlist.id, deezerIds, { download });
  let shown;
  const progress = () => (shown = toast(addedPartly(playlist, adder), 'info', WORKING_MS, shown));
  let trouble;
  try {
    if (adder.total > PART) progress();
    await adder.run(() => shown && progress());
    trouble = adder.skipped;
  } catch (e) {
    trouble = e;
  }
  refreshPlaylists();
  if (trouble) toast(adder.added ? addedPartly(playlist, adder) : trouble.message, 'error', 6000);
  return !trouble;
}

export async function addToPlaylist(playlist, deezerIds) {
  const complete = await addSongs(playlist, deezerIds);
  if (complete) toast(tr('collection.addedTo', { name: playlist.title }));
  return complete;
}

export async function createPlaylist(deezerIds = [], fields = {}, options = {}) {
  const n = get(playlists).mine.length + 1;
  let playlist;
  try {
    playlist = await api.createPlaylist({ title: tr('playlist.defaultTitle', { n }), ...fields });
  } catch (e) {
    toast(e.message, 'error');
    return null;
  }
  if (await addSongs(playlist, deezerIds, options)) toast(tr('collection.created', { name: playlist.title }));
  return playlist;
}
