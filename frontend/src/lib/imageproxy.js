const DEEZER_IMAGES = /^https:\/\/(?:cdn-images|e-cdns-images)\.dzcdn\.net\/images\//;
const SPOTIFY_IMAGES = /^https:\/\/i\.scdn\.co\/image\/(?=(?:ab6761610000(?:e5eb|5174|f178)|ab67616d0000(?:b273|1e02|4851))[0-9a-f]{24}$)/;
const SPOTIFY_HEADERS = /^https:\/\/i2o\.scdn\.co\/image\/(?=ab6761860000(?:1016|1666|660e|6fba)[0-9a-f]{24}$)/;

function proxyImage(url) {
  if (DEEZER_IMAGES.test(url)) return url.replace(DEEZER_IMAGES, '/api/img/');
  if (SPOTIFY_IMAGES.test(url)) return url.replace(SPOTIFY_IMAGES, '/api/img/spotify/');
  if (SPOTIFY_HEADERS.test(url)) return url.replace(SPOTIFY_HEADERS, '/api/img/spotify-header/');
  return url;
}

export function proxyImages(value) {
  if (typeof value === 'string') return proxyImage(value);
  if (Array.isArray(value)) return value.map(proxyImages);
  if (value && typeof value === 'object') {
    const out = {};
    for (const [k, v] of Object.entries(value)) out[k] = proxyImages(v);
    return out;
  }
  return value;
}

const SIZED = /^(\/api\/img\/[a-z]+\/[0-9a-f]{32}\/)\d+x\d+-/;
const SPOTIFY_SIZED = /^(\/api\/img\/spotify\/ab6761610000)(?:e5eb|5174|f178)([0-9a-f]{24})$/;
const SPOTIFY_SIZES = [
  [160, 'f178'],
  [320, '5174'],
  [640, 'e5eb'],
];
const SPOTIFY_COVER_SIZED = /^(\/api\/img\/spotify\/ab67616d0000)(?:b273|1e02|4851)([0-9a-f]{24})$/;
const SPOTIFY_COVER_SIZES = [
  [64, '4851'],
  [300, '1e02'],
  [640, 'b273'],
];
const HEADER_SIZED = /^(\/api\/img\/spotify-header\/ab6761860000)(?:1016|660e)([0-9a-f]{24})$/;
const HEADER_SIZES = [
  [1494, '660e'],
  [2660, '1016'],
];
const LOCAL_COVER = /^\/media\/(covers\/(?!headers\/).+\.jpg)$/;

export const LOCAL_COVER_SIZES = [64, 200, 300, 320, 640];
export const DEEZER_IMAGE_SIZES = [56, 64, 200, 250, 300, 320, 500, 640, 1000];

const fitSize = (sizes, px) => sizes.find((size) => size >= px) || sizes[sizes.length - 1];

export function sized(url, px) {
  if (!url) return url;
  if (LOCAL_COVER.test(url)) return url.replace(LOCAL_COVER, `/api/cover/${fitSize(LOCAL_COVER_SIZES, px)}/$1`);
  if (SPOTIFY_SIZED.test(url)) {
    const [, code] = SPOTIFY_SIZES.find(([size]) => size >= px) || SPOTIFY_SIZES[SPOTIFY_SIZES.length - 1];
    return url.replace(SPOTIFY_SIZED, `$1${code}$2`);
  }
  if (SPOTIFY_COVER_SIZED.test(url)) {
    const [, code] = SPOTIFY_COVER_SIZES.find(([size]) => size >= px) || SPOTIFY_COVER_SIZES[SPOTIFY_COVER_SIZES.length - 1];
    return url.replace(SPOTIFY_COVER_SIZED, `$1${code}$2`);
  }
  if (HEADER_SIZED.test(url)) {
    const [, code] = HEADER_SIZES.find(([size]) => size >= px) || HEADER_SIZES[HEADER_SIZES.length - 1];
    return url.replace(HEADER_SIZED, `$1${code}$2`);
  }
  const size = fitSize(DEEZER_IMAGE_SIZES, px);
  return url.replace(SIZED, `$1${size}x${size}-`);
}

export function artworkFor(url) {
  if (!url) return [];
  return [200, 300, 640].map((px) => ({ src: sized(url, px), sizes: `${px}x${px}`, type: 'image/jpeg' }));
}

export function srcsetOf(url, widths) {
  if (!url || !(LOCAL_COVER.test(url) || SIZED.test(url) || SPOTIFY_SIZED.test(url) || SPOTIFY_COVER_SIZED.test(url) || HEADER_SIZED.test(url))) return undefined;
  return widths.map((px) => `${sized(url, px)} ${px}w`).join(', ');
}

export const CARD_SIZES = '(max-width: 768px) calc(50vw - 32px), 180px';
