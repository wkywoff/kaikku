import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

global.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
global.window = { addEventListener() {} };
Object.defineProperty(global, 'navigator', { value: {}, configurable: true });

const MINUTE = 60000;
const lost = () => Promise.reject(new TypeError('Failed to fetch'));
const answer = (status, data) => async () => ({ ok: status < 400, status, headers: new Headers(), json: async () => data });
const badGateway = async () => ({ ok: false, status: 502, headers: new Headers(), json: async () => JSON.parse('<html>') });
let sent = [];
let answers = [];
let otherwise = lost;
global.fetch = (url, { body }) => {
  sent.push([url.replace('/api/me/', ''), JSON.parse(body)]);
  return (answers.shift() || otherwise)();
};

const { player } = await import('../src/lib/stores/player.js');
let hooks;
player.setHooks = (given) => (hooks = given);
await import('../src/lib/library.js');
const { me } = await import('../src/lib/stores/me.js');
me.set({ lastfm_scrobble: true });

const settle = () => new Promise((resolve) => setImmediate(resolve));
async function pass(ms) {
  for (let left = ms; left > 0; left -= 1000) {
    mock.timers.tick(Math.min(left, 1000));
    await settle();
  }
}
function scene(name, run) {
  test(name, async () => {
    mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 1_800_000_000_000 });
    sent = [];
    answers = [];
    otherwise = lost;
    try {
      await run();
    } finally {
      mock.timers.reset();
    }
  });
}

scene('a play lost on the way is sent again with its own time, then the listening time', async () => {
  answers = [lost, badGateway, answer(200, { id: 7 }), answer(204)];
  const playedAt = Date.now();
  const entry = { deezerId: '11', context: { kind: 'playlist', id: 'p1' } };
  const play = {};
  hooks.onPlayed(entry, play);
  hooks.onListened(play, 60000);
  entry.context = null;
  await settle();
  await pass(5000);
  const body = (later) => ({ deezer_id: '11', context: { kind: 'playlist', id: 'p1' }, played_at: playedAt, sent_at: playedAt + later });
  assert.deepEqual(sent, [['plays', body(0)], ['plays', body(1000)], ['plays', body(3000)], ['plays/7/listened', { ms: 60000 }]]);
  await pass(5 * MINUTE);
  assert.equal(sent.length, 4, 'what has arrived is not sent again');
});

scene('the listening time and a scrobble are sent again too', async () => {
  const play = {};
  answers = [answer(200, { id: 7 }), badGateway, answer(204)];
  hooks.onPlayed({ deezerId: '11' }, play);
  hooks.onListened(play, 90000);
  await settle();
  await pass(5000);
  assert.deepEqual(sent.slice(1), [['plays/7/listened', { ms: 90000 }], ['plays/7/listened', { ms: 90000 }]]);

  sent = [];
  answers = [lost, answer(204)];
  hooks.onScrobble({ deezerId: '11' }, 1799999800);
  await settle();
  await pass(5000);
  const scrobble = ['scrobbles', { deezer_id: '11', started_at: 1799999800 }];
  assert.deepEqual(sent, [scrobble, scrobble]);
});

scene('a play the server refuses is not sent again', async () => {
  otherwise = answer(404, { error: 'track lookup failed' });
  hooks.onPlayed({ deezerId: '404' }, {});
  await settle();
  await pass(5 * MINUTE);
  assert.equal(sent.length, 1);
});

scene('a phone that slept through the outage sends the play when it wakes up', async () => {
  let wakeUp;
  answers = [() => new Promise((_, reject) => (wakeUp = () => reject(new TypeError('Load failed')))), answer(200, { id: 7 })];
  const playedAt = Date.now();
  hooks.onPlayed({ deezerId: '11' }, {});
  await settle();
  mock.timers.setTime(playedAt + 60 * MINUTE);
  wakeUp();
  await settle();
  await pass(1000);
  assert.deepEqual(sent.map(([, body]) => [body.played_at, body.sent_at - playedAt]), [[playedAt, 0], [playedAt, 60 * MINUTE + 1000]]);
});

scene('after a few minutes without an answer the play is given up', async () => {
  hooks.onPlayed({ deezerId: '11' }, {});
  await settle();
  await pass(4 * MINUTE);
  const tries = sent.length;
  assert.ok(tries > 10 && tries < 20, `${tries} tries`);
  await pass(10 * MINUTE);
  assert.equal(sent.length, tries);
});
