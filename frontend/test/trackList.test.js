import { test } from 'node:test';
import assert from 'node:assert/strict';
import { renderSvelte } from './renderSvelte.js';

const listeners = {};
global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.location = { pathname: '/collection/tracks', search: '' };
global.history = { state: null, pushState() {}, replaceState() {} };
global.window = { addEventListener: (type, fn) => (listeners[type] = fn), removeEventListener() {} };
global.cancelAnimationFrame = () => {};

const { navigate } = await import('../src/lib/stores/nav.js');

const ROW = 56;
const songs = (count, more = () => ({})) =>
  Array.from({ length: count }, (_, i) => ({ deezerId: String(i), title: `Song ${i}`, artists: [], coverUrl: `/cover/${i}`, durationMs: 1000, ...more(i) }));

async function draw(rows, props = {}) {
  const html = await renderSvelte('components/TrackList.svelte', { rows, showCover: true, ...props });
  const px = (side) => Number(html.match(new RegExp(`padding-${side}: ?([\\d.]+)px`))?.[1]);
  return {
    html,
    drawn: [...html.matchAll(/aria-label="Song (\d+)"/g)].map((m) => Number(m[1])),
    eager: [...html.matchAll(/\/cover\/(\d+)[^>]*loading="eager"/g)].map((m) => Number(m[1])),
    above: px('top'),
    below: px('bottom'),
  };
}

const ON_SCREEN = Array.from({ length: 16 }, (_, k) => 2492 + k);
function comeBackTo(scroll) {
  history.state = { scroll };
  listeners.popstate();
}

test('a list of 5,000 songs draws the first screens and keeps the height of the rest', async () => {
  const { drawn, above, below } = await draw(songs(5000));
  assert.deepEqual(drawn, Array.from(drawn, (_, i) => i));
  assert.ok(drawn.length >= 20 && drawn.length <= 60, `${drawn.length} rows`);
  assert.equal(above + drawn.length * ROW + below, 5000 * ROW);
});

test('after "Back" the list is drawn where it was left', async () => {
  comeBackTo(140000);
  const { drawn, above, below } = await draw(songs(5000));
  assert.ok(ON_SCREEN.every((i) => drawn.includes(i)));
  assert.ok(drawn.length <= 80, `${drawn.length} rows`);
  assert.equal(above + drawn.length * ROW + below, 5000 * ROW, 'there is room to scroll back to the place');
  assert.equal((await draw(songs(100))).drawn.length, 100, 'a short list is drawn whole');
});

test('after "Back" only covers around the place that was left load at once', async () => {
  comeBackTo(140000);
  const long = await draw(songs(5000));
  assert.ok(ON_SCREEN.every((i) => long.eager.includes(i)));
  comeBackTo(0);
  const middling = await draw(songs(100));
  assert.ok(middling.eager.length < 40, `${middling.eager.length} covers`);
  comeBackTo(3000);
  assert.equal((await draw(songs(50))).eager.length, 50, 'a few songs far down a page may be the ones on screen');
  navigate('/library');
  assert.deepEqual((await draw(songs(100))).eager, []);
});

test('discs are headed where they start, whatever block of rows that falls into', async () => {
  const { html } = await draw(songs(25, (i) => ({ discNo: i < 10 ? 1 : i < 13 ? 2 : 3 })), { header: false });
  const order = [...html.matchAll(/class="disc[^>]*>[^<]*?(\d+)|aria-label="Song (\d+)"/g)].map((m) => (m[1] ? `disc ${m[1]}` : Number(m[2])));
  assert.deepEqual(order.slice(0, 2), ['disc 1', 0]);
  assert.equal(order[order.indexOf('disc 2') + 1], 10);
  assert.equal(order[order.indexOf('disc 3') + 1], 13);
  assert.equal(order.filter((x) => typeof x === 'string').length, 3);
});

test('columns hidden in one list stay in lists without a header to bring them back', async () => {
  const { localStorage: before } = global;
  global.localStorage = { ...before, getItem: (key) => (key === 'kaikku_tracklist_hidden' ? '{"list+plays":["plays","duration"]}' : null) };
  try {
    const played = () => songs(2, () => ({ plays: 1234567 }));
    assert.doesNotMatch((await draw(played(), { showPlays: true })).html, /1,234,567/);
    assert.match((await draw(played(), { showPlays: true, header: false })).html, /1,234,567/);
  } finally {
    global.localStorage = before;
  }
});
