import { api } from '../api.js';
import { lateNames } from '../albumLater.js';
import { rowFromDeezerTrack, rowFromCollectionTrack } from '../rows.js';
import { recordCategory } from '../format.js';
import { artistAndTitle, filterReleases, dedupeTracks, yearOf } from './model.js';

const PARALLEL_ALBUMS = 4;
const TRIES = 2;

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

const songItem = (row, track, year) => ({
  ...row,
  id: String(row.deezerId),
  kind: 'track',
  artist: row.artists.map((a) => a.name).join(', '),
  year,
  isrc: track.isrc || '',
});

export const trackItem = (track, album = null) => songItem(rowFromDeezerTrack(track, album), track, yearOf(album?.release_date));

const collectionItem = (track) => songItem(rowFromCollectionTrack(track), track, null);

export async function artistReleases(artistId) {
  return (await api.discoverArtistAlbums(artistId)).albums || [];
}

export function pickReleases(albums, filter) {
  return filterReleases(albums, filter, recordCategory);
}

const itemsOf = (tracks, album) => tracks.filter((tr) => tr.id).map((tr) => trackItem(tr, album));

export async function albumTracks(albumId, stillOpen = () => true) {
  const { album, tracks, names_pending: incomplete } = await api.discoverAlbum(albumId);
  const names = incomplete ? await lateNames(album.id, stillOpen) : {};
  return { album, items: itemsOf(tracks.map((tr) => (names[tr.id] ? { ...tr, contributors: names[tr.id] } : tr)), album) };
}

export async function playlistTracks(id) {
  const playlist = await api.getPlaylist(id);
  return { playlist, items: dedupeTracks(playlist.tracks.filter((tr) => tr.id).map(collectionItem), artistAndTitle) };
}

const byArtist = (artistId) => (item) => item.artists.some((a) => String(a.id) === String(artistId));

function songsBy(artistId, items) {
  const own = items.filter(byArtist(artistId));
  return own.length || items.some((item) => item.artists.some((a) => a.id)) ? own : items;
}

async function inParallel(list, work) {
  let next = 0;
  const worker = async () => {
    while (next < list.length) await work(list[next++]);
  };
  await Promise.all(Array.from({ length: Math.min(PARALLEL_ALBUMS, list.length) }, worker));
}

export async function artistTracks(artistId, albums, { onProgress = () => {}, cancelled = () => false } = {}) {
  const found = new Map();
  let missing = albums;
  onProgress(0, albums.length);
  for (let attempt = 0; attempt < TRIES && missing.length; attempt++) {
    await inParallel(missing, async (album) => {
      if (cancelled()) return;
      try {
        const { tracks } = await api.artistSongs(artistId, album.id);
        found.set(album, itemsOf(tracks, album));
        onProgress(found.size, albums.length);
      } catch {
      }
    });
    missing = albums.filter((album) => !found.has(album));
  }
  return { items: dedupeTracks(albums.flatMap((album) => songsBy(artistId, found.get(album) || []))), failed: missing.length };
}
