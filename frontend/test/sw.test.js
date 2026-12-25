import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const source = readFileSync(new URL('../src/sw.js', import.meta.url), 'utf8');

function installedApp() {
  const kept = new Map();
  let handler;
  const world = {
    URL,
    Response,
    Promise,
    self: { location: { origin: 'https://music.example' }, addEventListener: (type, fn) => type === 'fetch' && (handler = fn) },
    caches: {
      match: async (key) => kept.get(key)?.clone(),
      open: async () => ({ put: async (key, res) => kept.set(key, res) }),
    },
    fetch: null,
  };
  vm.runInNewContext(source, world);
  return async (path, answer) => {
    world.fetch = async () => answer();
    let shown;
    handler({ request: { method: 'GET', mode: 'navigate', url: `https://music.example${path}` }, respondWith: (res) => (shown = res) });
    const res = await shown;
    await new Promise((resolve) => setImmediate(resolve));
    return res.type === 'error' ? 'network error' : `${res.status} ${await res.text()}`;
  };
}

const page = (body, status = 200) => () => new Response(body, { status, headers: { 'Content-Type': 'text/html; charset=utf-8' } });
const offline = () => {
  throw new TypeError('Failed to fetch');
};

test('while the server restarts, the app opens from its copy', async () => {
  const open = installedApp();
  assert.equal(await open('/', page('502 Bad Gateway', 502)), '502 502 Bad Gateway', 'nothing kept yet');
  assert.equal(await open('/', offline), 'network error');
  assert.equal(await open('/album/9', page('the app')), '200 the app');
  for (const status of [500, 502, 503, 504]) assert.equal(await open('/', page('Bad Gateway', status)), '200 the app', status);
  assert.equal(await open('/library', offline), '200 the app');
  assert.equal(await open('/nowhere', page('no such page', 404)), '404 no such page');
  assert.equal(await open('/', page('a newer app')), '200 a newer app');
  assert.equal(await open('/', offline), '200 a newer app');
});

test('a picture opened in a tab does not take the place of the app', async () => {
  const open = installedApp();
  await open('/', page('the app'));
  const picture = () => new Response('a cover', { headers: { 'Content-Type': 'image/jpeg' } });
  assert.equal(await open('/media/covers/1.jpg', picture), '200 a cover');
  assert.equal(await open('/', offline), '200 the app');
});
