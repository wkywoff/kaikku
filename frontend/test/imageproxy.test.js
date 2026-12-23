import { test } from 'node:test';
import assert from 'node:assert/strict';
import { proxyImages } from '../src/lib/imageproxy.js';

test('proxyImages rewrites Deezer image links anywhere in a response', () => {
  const hash = '638e69b9caaf9f9f3f8826febea7b543';
  const got = proxyImages({
    artist: { name: 'Daft Punk', picture_url: `https://cdn-images.dzcdn.net/images/artist/${hash}/1000x1000-000000-80-0-0.jpg` },
    albums: [{ cover_url: `https://e-cdns-images.dzcdn.net/images/cover/${hash}/500x500-000000-80-0-0.jpg`, nb: 3 }],
    other: 'https://example.com/images/x.jpg',
    none: null,
  });
  assert.equal(got.artist.picture_url, `/api/img/artist/${hash}/1000x1000-000000-80-0-0.jpg`);
  assert.equal(got.albums[0].cover_url, `/api/img/cover/${hash}/500x500-000000-80-0-0.jpg`);
  assert.equal(got.albums[0].nb, 3);
  assert.equal(got.other, 'https://example.com/images/x.jpg');
  assert.equal(got.none, null);
});

test('sized picks the image size: Deezer by URL, downloaded covers via /api/cover', async () => {
  const { sized } = await import('../src/lib/imageproxy.js');
  const hash = '638e69b9caaf9f9f3f8826febea7b543';
  assert.equal(sized(`/api/img/cover/${hash}/1000x1000-000000-80-0-0.jpg`, 300), `/api/img/cover/${hash}/300x300-000000-80-0-0.jpg`);
  assert.equal(sized(`/api/img/artist/${hash}/250x250-000000-80-0-0.jpg`, 64), `/api/img/artist/${hash}/64x64-000000-80-0-0.jpg`);
  assert.equal(sized('/media/covers/3007dedab68318ab6e68b09ca79f17f7.jpg', 300), '/api/cover/300/covers/3007dedab68318ab6e68b09ca79f17f7.jpg');
  assert.equal(sized('/media/covers/artists/b224ceb79c858a8557b7ef1575c1df55.jpg', 64), '/api/cover/64/covers/artists/b224ceb79c858a8557b7ef1575c1df55.jpg');
  assert.equal(sized('/media/covers/custom/76a15063f67fb553a762eb0fb4fafa74.jpg', 120), '/api/cover/200/covers/custom/76a15063f67fb553a762eb0fb4fafa74.jpg');
  assert.equal(sized('/media/covers/3007dedab68318ab6e68b09ca79f17f7.jpg', 1000), '/api/cover/640/covers/3007dedab68318ab6e68b09ca79f17f7.jpg');
  assert.equal(sized(`/api/img/artist/${hash}/250x250-000000-80-0-0.jpg`, 120), `/api/img/artist/${hash}/200x200-000000-80-0-0.jpg`);
  assert.equal(sized(`/api/img/cover/${hash}/250x250-000000-80-0-0.jpg`, 2000), `/api/img/cover/${hash}/1000x1000-000000-80-0-0.jpg`);
  assert.equal(sized('/media/covers/headers/3007dedab68318ab6e68b09ca79f17f7.jpg', 640), '/media/covers/headers/3007dedab68318ab6e68b09ca79f17f7.jpg');
  assert.equal(sized('blob:http://localhost/abc', 300), 'blob:http://localhost/abc');
  assert.equal(sized(null, 300), null);
});

test('srcsetOf offers the same picture in several sizes, or nothing to choose from', async () => {
  const { srcsetOf } = await import('../src/lib/imageproxy.js');
  const hash = '638e69b9caaf9f9f3f8826febea7b543';
  assert.equal(
    srcsetOf(`/api/img/cover/${hash}/1000x1000-000000-80-0-0.jpg`, [200, 300]),
    `/api/img/cover/${hash}/200x200-000000-80-0-0.jpg 200w, /api/img/cover/${hash}/300x300-000000-80-0-0.jpg 300w`,
  );
  assert.equal(
    srcsetOf(`/api/img/artist/${hash}/200x200-000000-80-0-0.jpg`, [200, 320]),
    `/api/img/artist/${hash}/200x200-000000-80-0-0.jpg 200w, /api/img/artist/${hash}/320x320-000000-80-0-0.jpg 320w`,
  );
  assert.equal(
    srcsetOf('/media/covers/custom/3007dedab68318ab6e68b09ca79f17f7.jpg', [200, 300]),
    '/api/cover/200/covers/custom/3007dedab68318ab6e68b09ca79f17f7.jpg 200w, /api/cover/300/covers/custom/3007dedab68318ab6e68b09ca79f17f7.jpg 300w',
  );
  assert.equal(srcsetOf('blob:http://localhost/abc', [200, 300]), undefined);
  assert.equal(srcsetOf(null, [200, 300]), undefined);
});

test('artworkFor gives the lock screen three sizes of the cover', async () => {
  const { artworkFor } = await import('../src/lib/imageproxy.js');
  assert.deepEqual(artworkFor(null), []);
  const art = artworkFor('/media/covers/ab/cd.jpg');
  assert.deepEqual(art.map((a) => a.sizes), ['200x200', '300x300', '640x640']);
  assert.ok(art.every((a) => a.type === 'image/jpeg'));
});

test('image sizes match the ones the server cuts', async () => {
  const { readFile } = await import('node:fs/promises');
  const { LOCAL_COVER_SIZES, DEEZER_IMAGE_SIZES } = await import('../src/lib/imageproxy.js');
  const serverSizes = async (file, name) => {
    const src = await readFile(new URL(`../../internal/api/${file}`, import.meta.url), 'utf8');
    const map = src.match(new RegExp(`var ${name} = map\\[[a-z]+\\]bool\\{([^}]*)\\}`))[1];
    return [...map.matchAll(/"?(\d+)"?:\s*true/g)].map((m) => Number(m[1])).sort((a, b) => a - b);
  };
  assert.deepEqual(await serverSizes('covers.go', 'coverSizes'), LOCAL_COVER_SIZES);
  assert.deepEqual(await serverSizes('images.go', 'imageSizes'), DEEZER_IMAGE_SIZES);
});

test('Spotify artist pictures go through the proxy in the size asked for', async () => {
  const { sized, srcsetOf } = await import('../src/lib/imageproxy.js');
  const id = '8e05f88421fa634445ec5cfc';
  const got = proxyImages({ picture_url: `https://i.scdn.co/image/ab6761610000e5eb${id}`, cover: 'https://i.scdn.co/image/ab67616d0000b273abc' });
  assert.equal(got.picture_url, `/api/img/spotify/ab6761610000e5eb${id}`);
  assert.equal(got.cover, 'https://i.scdn.co/image/ab67616d0000b273abc');
  assert.equal(sized(got.picture_url, 64), `/api/img/spotify/ab6761610000f178${id}`);
  assert.equal(sized(got.picture_url, 320), `/api/img/spotify/ab67616100005174${id}`);
  assert.equal(sized(got.picture_url, 1000), `/api/img/spotify/ab6761610000e5eb${id}`);
  assert.equal(srcsetOf(got.picture_url, [160, 640]), `/api/img/spotify/ab6761610000f178${id} 160w, /api/img/spotify/ab6761610000e5eb${id} 640w`);
});

test('Spotify artist headers go through the proxy, wide or narrower', async () => {
  const { sized, srcsetOf } = await import('../src/lib/imageproxy.js');
  const id = 'deddc352191e57cc38400906';
  const got = proxyImages({ header_url: `https://i2o.scdn.co/image/ab67618600001016${id}`, other: `https://i2o.scdn.co/image/ab67616d00001016${id}` });
  assert.equal(got.header_url, `/api/img/spotify-header/ab67618600001016${id}`);
  assert.equal(got.other, `https://i2o.scdn.co/image/ab67616d00001016${id}`);
  assert.equal(sized(got.header_url, 800), `/api/img/spotify-header/ab6761860000660e${id}`);
  assert.equal(sized(got.header_url, 2000), `/api/img/spotify-header/ab67618600001016${id}`);
  assert.equal(
    srcsetOf(got.header_url, [1494, 2660]),
    `/api/img/spotify-header/ab6761860000660e${id} 1494w, /api/img/spotify-header/ab67618600001016${id} 2660w`,
  );
});

test('covers of announced albums come from Spotify in the size asked for', async () => {
  const { sized, srcsetOf } = await import('../src/lib/imageproxy.js');
  const picture = 'fa54f144aaaa31359fca2e1e';
  const cover = proxyImages({ cover_url: `https://i.scdn.co/image/ab67616d0000b273${picture}` }).cover_url;
  assert.equal(cover, `/api/img/spotify/ab67616d0000b273${picture}`);
  assert.equal(sized(cover, 64), `/api/img/spotify/ab67616d00004851${picture}`);
  assert.equal(sized(cover, 200), `/api/img/spotify/ab67616d00001e02${picture}`);
  assert.equal(sized(cover, 1000), cover);
  assert.match(srcsetOf(cover, [300, 640]), /ab67616d00001e02.* 300w, .*ab67616d0000b273.* 640w/);
});
