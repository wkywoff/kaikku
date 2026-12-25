import { derived, writable, get } from 'svelte/store';
import { api } from '../api.js';
import { createLoader } from '../loader.js';
import { toast } from './toast.js';
import { translate } from '../i18n.js';
import { lang } from './settings.js';
import { syncLikedContext } from '../library.js';

export const likedIds = writable(new Set());
export const songSuccessors = writable({});
export const savedAlbumIds = writable(new Set());
export const followedIds = writable(new Set());
export const playlists = writable({ mine: [], others: [] });

const tr = (key, vars) => translate(get(lang), key, vars);

const ids = createLoader(api.collection, (found) => {
  songSuccessors.set(found.successors || {});
  likedIds.set(new Set(found.liked));
  syncLikedContext(get(likedIds));
  savedAlbumIds.set(new Set(found.albums));
  followedIds.set(new Set(found.artists || []));
});
const lists = createLoader(api.playlists, (found) => playlists.set(found));

export const collectionLoaded = ids.loaded;
export const playlistsLoaded = lists.loaded;
export const collectionTried = derived([ids.tried, lists.tried], (both) => both.every(Boolean));

export const loadCollection = () => Promise.all([ids.load(), lists.load()]);
export const refreshPlaylists = lists.reload;

function toggleIn(store, ids, on) {
  store.update((set) => {
    const next = new Set(set);
    for (const each of ids) {
      if (on) next.add(each);
      else next.delete(each);
    }
    return next;
  });
}

function versionsOf(deezerId) {
  const successors = get(songSuccessors);
  const song = successors[deezerId] || deezerId;
  return [song, ...Object.keys(successors).filter((id) => successors[id] === song)];
}

export async function toggleLike(deezerId) {
  const on = !get(likedIds).has(deezerId);
  const versions = versionsOf(deezerId);
  toggleIn(likedIds, versions, on);
  try {
    await (on ? api.like(deezerId) : api.unlike(deezerId));
    if (!on) syncLikedContext(get(likedIds));
    toast(tr(on ? 'collection.liked' : 'collection.unliked'));
  } catch (e) {
    toggleIn(likedIds, versions, !on);
    toast(e.message, 'error');
  }
}

export async function toggleSaveAlbum(deezerId) {
  const on = !get(savedAlbumIds).has(deezerId);
  toggleIn(savedAlbumIds, [deezerId], on);
  try {
    await (on ? api.saveAlbum(deezerId) : api.unsaveAlbum(deezerId));
    toast(tr(on ? 'collection.albumSaved' : 'collection.albumRemoved'));
  } catch (e) {
    toggleIn(savedAlbumIds, [deezerId], !on);
    toast(e.message, 'error');
  }
}

export async function toggleFollow(deezerArtistId) {
  const on = !get(followedIds).has(deezerArtistId);
  toggleIn(followedIds, [deezerArtistId], on);
  try {
    await (on ? api.follow(deezerArtistId) : api.unfollow(deezerArtistId));
    toast(tr(on ? 'collection.followed' : 'collection.unfollowed'));
  } catch (e) {
    toggleIn(followedIds, [deezerArtistId], !on);
    toast(e.message, 'error');
  }
}

export async function addToPlaylist(playlist, deezerIds) {
  try {
    await api.addToPlaylist(playlist.id, deezerIds);
    toast(tr('collection.addedTo', { name: playlist.title }));
    refreshPlaylists();
    return true;
  } catch (e) {
    toast(e.message, 'error');
    return false;
  }
}

export async function createPlaylist(deezerIds = [], fields = {}, { download } = {}) {
  const n = get(playlists).mine.length + 1;
  try {
    const p = await api.createPlaylist({ title: tr('playlist.defaultTitle', { n }), ...fields });
    if (deezerIds.length) await api.addToPlaylist(p.id, deezerIds, { download });
    await refreshPlaylists();
    toast(tr('collection.created', { name: p.title }));
    return p;
  } catch (e) {
    toast(e.message, 'error');
    return null;
  }
}
