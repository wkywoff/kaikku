import { test } from 'node:test';
import assert from 'node:assert/strict';
import { retryDelay, unreachable } from '../src/lib/stores/player/outage.js';

test('only a missing answer means the server is out of reach', () => {
  assert.equal(unreachable(new TypeError('Failed to fetch')), true);
  assert.equal(unreachable({ status: 502, data: null }), true, 'nginx answers while the API restarts');
  assert.equal(unreachable({ status: 502, data: { error: 'ingest failed' } }), false);
  assert.equal(unreachable({ status: 404, data: null }), false);
  assert.equal(unreachable({ status: 500, data: null }), false);
});

test('the pause between tries grows and stays at 15 s', () => {
  assert.deepEqual([0, 1, 2, 3, 4, 5, 50].map(retryDelay), [1000, 2000, 4000, 8000, 15000, 15000, 15000]);
});
