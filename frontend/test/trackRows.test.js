import { test } from 'node:test';
import assert from 'node:assert/strict';
import { renderSvelte } from './renderSvelte.js';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.location = { pathname: '/uploads/k1', search: '' };
global.history = { state: null, pushState() {}, replaceState() {} };
global.window = { addEventListener() {}, removeEventListener() {} };

const { me } = await import('../src/lib/stores/me.js');

test('only an admin is offered to edit a song linked from the catalog', async () => {
  const pencil = async (user, id = '888') => {
    me.set(user);
    const rows = [{ key: 1, id, other: true, state: 'done', title: 'Linked', artists: [], durationMs: 1000 }];
    const html = await renderSvelte('components/upload/TrackRows.svelte', { rows, albumId: 'k1', upload() {} });
    assert.match(html, /Linked/);
    return html.includes('pencil');
  };
  assert.equal(await pencil({ is_admin: false, can_upload: true }), false);
  assert.equal(await pencil({ is_admin: false, can_upload: true }, 'k12'), true, 'a song from another release of their own');
  assert.equal(await pencil({ is_admin: true }), true);
});
