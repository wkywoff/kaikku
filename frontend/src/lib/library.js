import { get } from 'svelte/store';
import { api } from './api.js';
import { player, select } from './stores/player.js';
import { rowFromDeezerTrack, rowFromCollectionTrack, rowsOfAlbum } from './rows.js';
import { canEdit, me } from './stores/me.js';
import { toast } from './stores/toast.js';
import { resend } from './resend.js';

export function isCurrentRow(row, current) {
  if (!current) return false;
  if (current.deezerId && row.deezerId === current.deezerId) return true;
  return !!current.id && row.libraryTrackId === current.id;
}

export function playerEntry(row, context = null) {
  return {
    id: row.libraryTrackId || null,
    deezerId: row.deezerId || null,
    title: row.title,
    artists: row.artists || [],
    artist: (row.artists || []).map((a) => a.name).join(', '),
    artistHref: row.artists?.[0]?.href || null,
    album: row.album?.title || '',
    albumHref: row.album?.href || null,
    coverUrl: row.coverUrl || null,
    durationMs: row.durationMs,
    context,
    ...(row.artistsUnsure && { artistsUnsure: true }),
  };
}

export function playRows(rows, index, context = null, { chosen = index !== null } = {}) {
  const entries = [];
  let start = -1;
  const skipHidden = !get(canEdit);
  rows.forEach((r, i) => {
    if (!r.libraryTrackId && !r.deezerId) return;
    if (r.hidden && skipHidden) return;
    if (i === index) start = entries.length;
    entries.push(playerEntry(r, context));
  });
  if (index === null) start = entries.length ? null : -1;
  if (start === -1) return;
  return player.playQueue(entries, start, { chosen });
}

export const playingContext = select(player, (s) => [s.queue, s.index], (s) => s.queue[s.index]?.context || null);

export function isContext(ctx, kind, id = '') {
  return !!ctx && ctx.kind === kind && String(ctx.id ?? '') === String(id ?? '');
}

export function syncContext(kind, id, rows) {
  dropContext((ctx) => isContext(ctx, kind, id), (entry) => rows.some((r) => isCurrentRow(r, entry)));
}

export function syncLikedContext(ids) {
  dropContext((ctx) => ctx?.kind === 'liked', (entry) => ids.has(entry.deezerId));
}

function dropContext(matches, stillThere) {
  for (const entry of get(player).queue) {
    if (matches(entry.context) && !stillThere(entry)) player.patchEntry(entry, { context: null });
  }
}

export async function playOrSay(start) {
  try {
    await start();
  } catch (e) {
    toast(e.message, 'error');
  }
}

export async function playFrom(kind, id, loadRows) {
  const s = get(player);
  if (isContext(s.queue[s.index]?.context, kind, id)) return player.toggle();
  const rows = await loadRows();
  if (!rows.length) return;
  return playRows(rows, null, { kind, id }, { chosen: false });
}

export const playAlbum = (id) => playFrom('album', id, async () => rowsOfAlbum(await api.discoverAlbum(id)));
export const playArtistTop = (id) => playFrom('artist', id, async () => (await api.discoverArtist(id)).top.map((tr) => rowFromDeezerTrack(tr)));
export const playPlaylist = (id) => playFrom('playlist', id, async () => (await api.getPlaylist(id)).tracks.map(rowFromCollectionTrack));
export const playMix = (id) => playFrom('mix', id, async () => (await api.mix(id)).tracks.map(mixRow));

export const mixRow = (tr) => ({ ...rowFromDeezerTrack(tr), trackNo: null, discNo: null });

export function queueRow(row) {
  player.addToQueue(playerEntry(row));
}

export function queueRows(rows) {
  player.appendToQueue(rows.map((row) => playerEntry(row)));
}

export function playNextRow(row) {
  player.playNext(playerEntry(row));
}

export function rowFromEntry(entry) {
  return {
    deezerId: entry.deezerId || null,
    libraryTrackId: entry.id || null,
    title: entry.title,
    artists: entry.artists?.length ? entry.artists : [{ name: entry.artist, href: entry.artistHref || null }],
    album: entry.album ? { title: entry.album, href: entry.albumHref || null } : null,
    coverUrl: entry.coverUrl || null,
    durationMs: entry.durationMs,
  };
}

export function mainArtistId(entry) {
  const a = entry?.artists?.[0];
  if (a?.id) return String(a.id);
  const href = a?.href || entry?.artistHref || '';
  return href.match(/^\/artist\/(\d+|k[1-9]\d*)/)?.[1] || null;
}

async function radioRows(artistId, exclude = new Set()) {
  const { tracks } = await api.artistRadio(artistId);
  return tracks.map((tr) => rowFromDeezerTrack(tr)).filter((r) => !exclude.has(r.deezerId));
}

export async function playWithSimilar(row) {
  const artistId = row.deezerId ? mainArtistId(row) : null;
  const context = artistId ? { kind: 'artist', id: artistId } : null;
  const similar = artistId ? radioRows(artistId, new Set([row.deezerId])).catch(() => []) : Promise.resolve([]);
  await playRows([row], 0, context);
  const rows = await similar;
  const s = get(player);
  if (!rows.length || s.queue.length !== 1 || s.queue[0].deezerId !== row.deezerId) return;
  return player.appendToQueue(rows.map((r) => playerEntry(r, context)));
}

export async function playArtistRadio(artistId, firstRow = null) {
  const rows = await radioRows(artistId, new Set(firstRow ? [firstRow.deezerId] : []));
  return playRows(firstRow ? [firstRow, ...rows] : rows, firstRow ? 0 : null, { kind: 'artist', id: artistId }, { chosen: false });
}

async function completeArtists(entry) {
  if (!entry.deezerId || entry.artistsChecked || (!entry.artistsUnsure && entry.artists?.length > 1)) return;
  entry.artistsChecked = true;
  try {
    const tr = await api.discoverTrack(entry.deezerId);
    if (!tr.contributors?.length || (tr.contributors.length < 2 && !entry.artistsUnsure)) return;
    const artists = rowFromDeezerTrack(tr).artists;
    player.patchEntry(entry, { artists, artist: artists.map((a) => a.name).join(', '), artistsUnsure: undefined });
  } catch {
    entry.artistsChecked = false;
  }
}

player.setHooks({
  onTrackStart(entry) {
    completeArtists(entry);
    if (entry.deezerId && get(me)?.lastfm_scrobble) api.lastfmNowPlaying(entry.deezerId).catch(() => {});
  },
  onPlayed({ deezerId, context }, play) {
    const playedAt = Date.now();
    if (deezerId) play.recorded = resend((options) => api.recordPlay(deezerId, context, playedAt, options)).catch(() => null);
  },
  onListened(play, ms) {
    play.recorded?.then((r) => r?.id && resend((options) => api.playListened(r.id, ms, options)).catch(() => {}));
  },
  onScrobble({ deezerId }, startedAt) {
    if (deezerId && get(me)?.lastfm_scrobble) resend((options) => api.lastfmScrobble(deezerId, startedAt, options)).catch(() => {});
  },
  async autoplay(last, queue) {
    const artistId = mainArtistId(last);
    if (!artistId) return [];
    const rows = await radioRows(artistId, new Set(queue.map((e) => e.deezerId).filter(Boolean)));
    return rows.map((r) => playerEntry(r, { kind: 'artist', id: artistId }));
  },
});
