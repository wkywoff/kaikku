import { test } from 'node:test';
import assert from 'node:assert/strict';
import { loadError } from '../src/lib/loadError.js';

const lost = new TypeError('Failed to fetch');
const busy = Object.assign(new Error('deezer is busy'), { status: 502 });
const gone = Object.assign(new Error('album not found'), { status: 404 });

test('a failed refresh leaves the page that is already shown', () => {
  assert.equal(loadError(lost, { title: 'Shown' }), '');
  assert.equal(loadError(busy, { title: 'Shown' }), '');
});

test('with nothing to show, or a release that is gone, the error takes the page', () => {
  assert.equal(loadError(lost, undefined), 'Failed to fetch');
  assert.equal(loadError(busy, null), 'deezer is busy');
  assert.equal(loadError(gone, { title: 'Shown' }), 'album not found');
});
