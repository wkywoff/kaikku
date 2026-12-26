import { test } from 'node:test';
import assert from 'node:assert/strict';

const storage = new Map([['kaikku_tierlist', '{"v":1}']]);
global.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};

const { clearAccountData } = await import('../src/lib/signout.js');

test('the next person on this browser does not find an unfinished tier list', () => {
  clearAccountData();
  assert.equal(storage.has('kaikku_tierlist'), false);
});
