import { api } from '../api.js';
import { rowFromDeezerTrack, rowFromCollectionTrack } from '../rows.js';
import { recordCategory } from '../format.js';
import { filterReleases, dedupeTracks, yearOf } from './model.js';

const PARALLEL_ALBUMS = 4;

export function releaseItem(album) {
  return {
    id: String(album.id),
    kind: 'release',
    title: album.title,
    artist: album.artist_name || '',
    year: yearOf(album.release_date),
    recordType: album.record_type || '',
    coverUrl: album.cover_url || null,
  };
}

export function trackItem(track, album = null) {
  const row = rowFromDeezerTrack(track, album);
  return {
    ...row,
    id: String(row.deezerId),
    kind: 'track',
    artist: row.artists.map((a) => a.name).join(', '),
    year: yearOf(album?.release_date),
    isrc: track.isrc || '',
  };
}

function collectionItem(track) {
  const row = rowFromCollectionTrack(track);
  return { ...row, id: String(row.deezerId), kind: 'track', artist: row.artists.map((a) => a.name).join(', '), year: null, isrc: track.isrc || '' };
}

export async function artistReleases(artistId) {
  return (await api.discoverArtistAlbums(artistId)).albums || [];
}

export function pickReleases(albums, filter) {
  return filterReleases(albums, filter, recordCategory);
}

export async function albumTracks(albumId) {
  const { album, tracks } = await api.discoverAlbum(albumId);
  return { album, items: tracks.filter((tr) => tr.id).map((tr) => trackItem(tr, album)) };
}

export async function playlistTracks(id) {
  const playlist = await api.getPlaylist(id);
  return { playlist, items: dedupeTracks(playlist.tracks.filter((tr) => tr.id).map(collectionItem)) };
}

const byArtist = (artistId) => (item) => item.artists.some((a) => String(a.id) === String(artistId));

export async function artistTracks(artistId, albums, { onProgress = () => {}, cancelled = () => false } = {}) {
  const found = new Array(albums.length);
  let next = 0;
  let done = 0;
  onProgress(0, albums.length);
  async function worker() {
    while (next < albums.length && !cancelled()) {
      const i = next++;
      try {
        found[i] = (await albumTracks(albums[i].id)).items;
      } catch {
        found[i] = [];
      }
      onProgress(++done, albums.length);
    }
  }
  await Promise.all(Array.from({ length: Math.min(PARALLEL_ALBUMS, albums.length) }, worker));
  const items = found.flatMap((list) => {
    if (!list?.length) return [];
    const own = list.filter(byArtist(artistId));
    return own.length || list.some((item) => item.artists.some((a) => a.id)) ? own : list;
  });
  return dedupeTracks(items);
}
