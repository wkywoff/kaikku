const ID = '(\\d+|k[1-9]\\d*)';
const bare = new RegExp(`^${ID}$`);

export const isLocalId = (id) => /^k[1-9]\d*$/.test(String(id ?? ''));

function idFrom(text, kind) {
  const s = text.trim();
  if (bare.test(s)) return s;
  return s.match(new RegExp(`/${kind}/${ID}(?:[/?#]|$)`))?.[1] || null;
}

export function trackIdFrom(text) {
  const s = text.trim();
  if (bare.test(s)) return s;
  return s.match(new RegExp(`[?&]track=${ID}(?:&|#|$)`))?.[1] || idFrom(s, 'track');
}

export const albumIdFrom = (text) => idFrom(text, 'album');

export const artistIdFrom = (text) => idFrom(text, 'artist');

export const spotifyArtistUrl = (id) => `https://open.spotify.com/artist/${id}`;
export const spotifyAlbumUrl = (id) => `https://open.spotify.com/album/${id}`;

const LINK_NAMES = {
  INSTAGRAM: 'Instagram',
  FACEBOOK: 'Facebook',
  TWITTER: 'X',
  WIKIPEDIA: 'Wikipedia',
  YOUTUBE: 'YouTube',
  TIKTOK: 'TikTok',
  SOUNDCLOUD: 'SoundCloud',
};

export function linkName(name) {
  const key = String(name || '').toUpperCase();
  return LINK_NAMES[key] || key.charAt(0) + key.slice(1).toLowerCase();
}

export const isShortDeezerLink = (text) => /link\.deezer\.com|deezer\.page\.link/.test(text);
