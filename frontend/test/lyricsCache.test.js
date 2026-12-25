import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };

const MINUTE = 60000;
const texts = {};
let asked = 0;
let down = false;
global.fetch = async (url) => {
  asked++;
  if (down) throw new TypeError('Failed to fetch');
  return { ok: true, status: 200, headers: new Headers(), json: async () => ({ lyrics: texts[url.split('/').pop()] ?? null }) };
};

const { fetchLyrics, forgetLyrics } = await import('../src/lib/lyricsCache.js');

async function opened(id) {
  const before = asked;
  const text = await fetchLyrics(id);
  return `${text?.lines?.[0]?.t ?? 'none'}, asked ${asked - before}`;
}

test('"no lyrics" is asked again after a few minutes, a text is kept', async () => {
  mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    texts.old = { lines: [{ t: 'la' }] };
    assert.equal(await opened('new'), 'none, asked 1');
    assert.equal(await opened('old'), 'la, asked 1');
    mock.timers.tick(5 * MINUTE);
    assert.equal(await opened('new'), 'none, asked 0');
    texts.new = { lines: [{ t: 'here' }] };
    mock.timers.tick(6 * MINUTE);
    assert.equal(await opened('new'), 'here, asked 1');
    mock.timers.tick(60 * MINUTE);
    assert.equal(await opened('new'), 'here, asked 0');
    assert.equal(await opened('old'), 'la, asked 0');
  } finally {
    mock.timers.reset();
  }
});

test('a failed request is not kept, an edited text is asked for again', async () => {
  down = true;
  await assert.rejects(fetchLyrics('late'));
  down = false;
  texts.late = { lines: [{ t: 'late' }] };
  assert.equal(await opened('late'), 'late, asked 1');
  assert.equal(await opened('late'), 'late, asked 0');
  texts.late = { lines: [{ t: 'edited' }] };
  forgetLyrics('late');
  assert.equal(await opened('late'), 'edited, asked 1');
});
