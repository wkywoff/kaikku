import { api } from './api.js';

export const PART = 50;

const isSongGone = (e) => e.status === 404 && e.message.startsWith('track lookup failed');

export function partsOf(list, size) {
  const parts = [];
  for (let i = 0; i < list.length; i += size) parts.push(list.slice(i, i + size));
  return parts;
}

export function createSongAdder(playlistId, songs, options) {
  const parts = partsOf(songs, PART);
  const adder = {
    total: songs.length,
    added: 0,
    skipped: null,
    async run(onProgress) {
      while (parts.length) {
        const [part] = parts;
        let again = [];
        try {
          await api.addToPlaylist(playlistId, part, options);
          adder.added += part.length;
        } catch (e) {
          if (!isSongGone(e)) throw e;
          if (part.length > 1) again = partsOf(part, Math.ceil(part.length / 2));
          else adder.skipped = e;
        }
        parts.splice(0, 1, ...again);
        onProgress?.(songs.length - parts.flat().length);
      }
    },
  };
  return adder;
}
