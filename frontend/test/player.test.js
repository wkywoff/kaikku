import { test } from 'node:test';
import assert from 'node:assert/strict';

class FakeAudio {
  constructor() {
    FakeAudio.instances.push(this);
    this._src = '';
    this.currentTime = 0;
    this.duration = NaN;
    this.preload = '';
    this._listeners = {};
    this.playCalls = 0;
    this.currentTimeAtPlay = null;
    this.paused = true;
    this.ended = false;
  }
  set src(v) {
    this._src = v;
    this.paused = true;
  }
  get src() {
    return this._src;
  }
  addEventListener(type, fn) {
    (this._listeners[type] ||= []).push(fn);
  }
  removeEventListener(type, fn) {
    this._listeners[type] = (this._listeners[type] || []).filter((f) => f !== fn);
  }
  dispatch(type) {
    for (const fn of this._listeners[type] || []) fn();
  }
  play() {
    this.playCalls++;
    this.currentTimeAtPlay = this.currentTime;
    this.paused = false;
    this.ended = false;
    this.dispatch('play');
    return Promise.resolve();
  }
  pause() {
    this.paused = true;
    this.dispatch('pause');
  }
  finish() {
    this.paused = true;
    this.ended = true;
    this.dispatch('pause');
    this.dispatch('ended');
  }
  load() {}
  removeAttribute() {}
}
FakeAudio.instances = [];

function fakeNode() {
  return { connect: (dest) => dest };
}

class FakeAudioContext {
  constructor() {
    this.destination = fakeNode();
    this.currentTime = 0;
    this.state = 'running';
    this.gainCalls = [];
    this.gainNodes = [];
    FakeAudioContext.first ??= this;
    FakeAudioContext.last = this;
  }
  createMediaElementSource() {
    return fakeNode();
  }
  createGain() {
    const node = fakeNode();
    const calls = this.gainCalls;
    this.gainNodes.push(node);
    node.gain = {
      value: 1,
      setValueAtTime(v, t) {
        calls.push(['setValueAtTime', v, t]);
      },
      linearRampToValueAtTime(v, t) {
        calls.push(['linearRampToValueAtTime', v, t]);
      },
      cancelScheduledValues(t) {
        calls.push(['cancelScheduledValues', t]);
      },
    };
    return node;
  }
  resume() {
    return Promise.resolve();
  }
}

const storage = new Map();
global.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
global.Audio = FakeAudio;
const windowListeners = {};
global.window = {
  AudioContext: FakeAudioContext,
  addEventListener: (type, fn) => (windowListeners[type] ||= []).push(fn),
};
const mediaSession = { metadata: null, playbackState: 'none', setActionHandler() {}, setPositionState() {} };
Object.defineProperty(global, 'navigator', { value: { mediaSession }, configurable: true });
global.MediaMetadata = function (data) {
  return data;
};

const streamedUrls = [];
const deezerLibrary = {};
const jobs = {};
const radioTracks = {};
const held = new Map();
const failingLinks = new Set();
const notFoundLinks = new Set();
const serverLiked = [];
const serverSuccessors = {};
const failingUnlikes = new Set();
const fakeFetch = async (url) => {
  for (const [part, gate] of held) if (url.includes(part)) await gate;
  const json = (data) => ({ ok: true, status: 200, json: async () => data });
  const deezer = url.match(/\/stream\/deezer\/(\w+)\/url$/);
  if (deezer) {
    streamedUrls.push(url);
    const id = deezer[1];
    if (failingLinks.has(id)) return { ok: false, status: 502, json: async () => ({ error: 'ingest failed: deezer busy' }) };
    if (notFoundLinks.has(id)) return { ok: false, status: 404, json: async () => ({ error: 'not found on YouTube', reason: 'not_found' }) };
    if (deezerLibrary[id]) {
      return json({ status: 'duplicate', track_id: deezerLibrary[id], url: `https://fake/media/${id}.m4a`, gain_db: -2 });
    }
    jobs[id] ||= { status: 'processing' };
    return json({ status: 'queued', job_id: id, url: `/api/stream/deezer/${id}?st=sig&e=1`, gain_db: 0 });
  }
  const liked = url.match(/\/me\/liked\/(\w+)$/);
  if (liked) return failingUnlikes.has(liked[1]) ? { ok: false, status: 502, json: async () => ({ error: 'unlike failed' }) } : json({});
  if (url.endsWith('/me/collection')) return json({ liked: serverLiked, successors: serverSuccessors, albums: [], artists: [] });
  if (url.endsWith('/playlists')) return json({ mine: [], others: [] });
  const radio = url.match(/\/discover\/artists\/(\w+)\/radio$/);
  if (radio && radioTracks[radio[1]]) return json({ tracks: radioTracks[radio[1]] });
  const job = url.match(/\/ingest\/(\w+)$/);
  if (job && jobs[job[1]]) return json({ job_id: job[1], ...jobs[job[1]] });
  if (url.includes('/stream-url')) {
    streamedUrls.push(url);
    if (url.includes('evicted')) return { ok: false, status: 404, json: async () => ({ error: 'track not found' }) };
    const gain_db = url.includes('loud') ? -6 : 0;
    return { ok: true, status: 200, json: async () => ({ url: 'https://fake/' + url, gain_db }) };
  }
  return { ok: false, status: 404, json: async () => ({ error: 'not found' }) };
};
global.fetch = async (url) => ({ headers: new Headers(), ...(await fakeFetch(url)) });

const { player } = await import('../src/lib/stores/player.js');
const { settings } = await import('../src/lib/stores/settings.js');
settings.set('crossfade', true);
settings.set('crossfadeSeconds', 4);

test('playQueue starts the first track and requests a signed URL', async () => {
  streamedUrls.length = 0;
  const tracks = [
    { id: 'track1', title: 'One', durationMs: 200000 },
    { id: 'track2', title: 'Two', durationMs: 200000 },
  ];
  await player.playQueue(tracks, 0);

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0);
  assert.equal(s.queue.length, 2);
  assert.ok(streamedUrls.some((u) => u.includes('track1')));
});

test('manual next() is immediate — no crossfade bookkeeping involved', async () => {
  const tracks = [
    { id: 'x1', title: 'X1' },
    { id: 'x2', title: 'X2' },
  ];
  await player.playQueue(tracks, 0);
  await player.next();

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 1);
});

test('setVolume clamps to [0, 1] and persists to localStorage', () => {
  player.setVolume(1.5);
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.volume, 1);

  player.setVolume(-0.3);
  player.subscribe((v) => (s = v))();
  assert.equal(s.volume, 0);

  assert.equal(localStorage.getItem('kaikku_volume'), '0');
});

test('removeFromQueue on the currently playing track advances or stops cleanly', async () => {
  const tracks = [
    { id: 'r1', title: 'R1' },
    { id: 'r2', title: 'R2' },
  ];
  await player.playQueue(tracks, 0);
  await player.removeFromQueue(0);

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue.length, 1);
  assert.equal(s.queue[0].id, 'r2');
  assert.equal(s.index, 0);
});

test('removeFromQueue removing everything stops playback cleanly', async () => {
  const tracks = [{ id: 'solo', title: 'Solo' }];
  await player.playQueue(tracks, 0);
  await player.removeFromQueue(0);

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue.length, 0);
  assert.equal(s.index, -1);
});

test('moveInQueue swaps two tracks and keeps index pointing at the same playing track', async () => {
  const tracks = [
    { id: 'm1', title: 'M1' },
    { id: 'm2', title: 'M2' },
  ];
  await player.playQueue(tracks, 0);
  player.moveInQueue(0, 1);

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue[0].id, 'm2');
  assert.equal(s.queue[1].id, 'm1');
  assert.equal(s.index, 1);
});

test('moveInQueueTo drags a track to another place and keeps the playing one current', async () => {
  const tracks = ['d0', 'd1', 'd2', 'd3'].map((id) => ({ id, title: id }));
  await player.playQueue(tracks, 1);
  player.moveInQueueTo(3, 2);
  let s;
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((t) => t.id), ['d0', 'd1', 'd3', 'd2']);
  assert.equal(s.index, 1);
  player.moveInQueueTo(0, 3);
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((t) => t.id), ['d1', 'd3', 'd2', 'd0']);
  assert.equal(s.queue[s.index].id, 'd1');
});

test('volume normalization is off by default: gain_db is ignored until enabled', async () => {
  settings.set('normalize', false);
  player.setVolume(0.5);
  await player.playQueue([{ id: 'loud0', title: 'Loud' }], 0);
  assert.equal(FakeAudioContext.last.gainNodes[0].gain.value, 0.5, 'громкость оригинала');
});

test('track gain_db scales the slot gain together with the volume', async () => {
  settings.set('normalize', true);
  player.setVolume(0.5);
  await player.playQueue([{ id: 'loud1', title: 'Loud' }], 0);
  const gain = FakeAudioContext.last.gainNodes[0].gain.value;
  assert.ok(Math.abs(gain - 0.5 * Math.pow(10, -6 / 20)) < 1e-9, `gain = ${gain}`);

  player.setVolume(1);
  assert.ok(Math.abs(FakeAudioContext.last.gainNodes[0].gain.value - Math.pow(10, -6 / 20)) < 1e-9);

  settings.set('normalize', false);
  assert.equal(FakeAudioContext.last.gainNodes[0].gain.value, 1);
});

test('a track that keeps failing is retried once, not in an endless loop', async () => {
  const tracks = [{ id: 'broken', title: 'Broken' }];
  await player.playQueue(tracks, 0);
  const el = FakeAudio.instances[0];
  const fetchesFor = () => streamedUrls.filter((u) => u.includes('broken')).length;
  const before = fetchesFor();

  for (let i = 0; i < 5; i++) {
    el.dispatch('error');
    await new Promise((r) => setTimeout(r, 0));
  }

  assert.equal(fetchesFor() - before, 1, 'ровно одна попытка перевыпустить ссылку');
  let s;
  player.subscribe((v) => (s = v))();
  assert.ok(s.error, 'после неудачного повтора показывается ошибка');

  el.dispatch('playing');
  el.dispatch('error');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(fetchesFor() - before, 2);
});

test('shuffle keeps the current track playing and restores the original order', async () => {
  const tracks = ['s1', 's2', 's3', 's4', 's5'].map((id) => ({ id, title: id }));
  await player.playQueue(tracks, 2);
  let s;
  player.toggleShuffle();
  player.subscribe((v) => (s = v))();
  assert.equal(s.shuffle, true);
  assert.equal(s.queue[s.index].id, 's3', 'играющий трек не меняется');
  assert.deepEqual([...s.queue.map((t) => t.id)].sort(), ['s1', 's2', 's3', 's4', 's5']);

  player.toggleShuffle();
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((t) => t.id), ['s1', 's2', 's3', 's4', 's5']);
  assert.equal(s.index, 2);
});

test('with shuffle on, Play of a whole album starts from a random track, a picked track plays first', async () => {
  const tracks = ['r1', 'r2', 'r3', 'r4'].map((id) => ({ id, title: id }));
  const random = Math.random;
  Math.random = () => 0;
  try {
    await player.playQueue([{ id: 'r0', title: 'r0' }], 0);
    player.toggleShuffle();
    let s;
    await player.playQueue(tracks, null);
    player.subscribe((v) => (s = v))();
    assert.equal(s.queue[s.index].id, 'r2');
    assert.deepEqual([...s.queue.map((t) => t.id)].sort(), ['r1', 'r2', 'r3', 'r4']);

    await player.playQueue(tracks, 0);
    player.subscribe((v) => (s = v))();
    assert.equal(s.queue[s.index].id, 'r1', 'выбранный трек играет первым');
  } finally {
    Math.random = random;
    player.toggleShuffle();
  }
});

test('repeat all wraps next() to the start; repeat one restarts on end', async () => {
  const tracks = [{ id: 'w1', title: 'W1' }, { id: 'w2', title: 'W2' }];
  await player.playQueue(tracks, 1);
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(player.canGoNext(s), false, 'без повтора после последнего ничего нет');

  player.cycleRepeat();
  await player.next();
  player.subscribe((v) => (s = v))();
  assert.equal(s.repeat, 'all');
  assert.equal(s.index, 0);

  player.cycleRepeat();
  const el = FakeAudio.instances[0];
  el.currentTime = 120;
  const plays = el.playCalls;
  el.finish();
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0, 'повтор одного трека не переключает трек');
  assert.equal(el.currentTime, 0);
  assert.equal(el.playCalls, plays + 1);

  player.cycleRepeat();
  player.subscribe((v) => (s = v))();
  assert.equal(s.repeat, 'off');
});

test('prev() restarts the track after 3 s, otherwise goes back', async () => {
  const tracks = [{ id: 'p1', title: 'P1' }, { id: 'p2', title: 'P2' }];
  await player.playQueue(tracks, 1);
  const el = FakeAudio.instances[0];
  el.currentTime = 42;
  await player.prev();
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 1);
  assert.equal(el.currentTime, 0);
  await player.prev();
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0);
});

test('a track not in the library plays from the stream link right away', async () => {
  streamedUrls.length = 0;
  const el = FakeAudio.instances[0];
  const entry = { id: null, deezerId: 'dz1', title: 'New', source: { url: '/api/stream/deezer/dz1?st=a&e=1', gainDb: 0 } };
  await player.playQueue([entry], 0);
  assert.equal(el.src, '/api/stream/deezer/dz1?st=a&e=1', 'ссылка из клика — без лишних запросов');
  assert.equal(streamedUrls.length, 0);

  el.dispatch('error');
  await new Promise((r) => setTimeout(r, 0));
  assert.ok(streamedUrls.some((u) => u.endsWith('/stream/deezer/dz1/url')));
  assert.equal(el.src, '/api/stream/deezer/dz1?st=sig&e=1');

  deezerLibrary.dz1 = 'lib-dz1';
  el.dispatch('playing');
  el.dispatch('error');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(el.src, 'https://fake/media/dz1.m4a');
  assert.equal(entry.id, 'lib-dz1');
});

test('playRows queues the whole list: undownloaded tracks stream, downloaded ones play from the library', async () => {
  const { playRows, isCurrentRow } = await import('../src/lib/library.js');
  streamedUrls.length = 0;
  const el = FakeAudio.instances[0];
  const rows = [
    { deezerId: 'dz2', title: 'Fresh', artists: [{ name: 'Someone' }], durationMs: 180000 },
    { libraryTrackId: 'have1', deezerId: 'dz3', title: 'Old', artists: [] },
    { title: 'No source' },
  ];

  await playRows(rows, 0);
  assert.equal(el.src, '/api/stream/deezer/dz2?st=sig&e=1', 'нескачанный трек сразу играет потоком');
  let s;
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((t) => t.title), ['Fresh', 'Old'], 'в очереди весь список, а не только скачанное');
  assert.ok(isCurrentRow(rows[0], s.queue[s.index]), 'строка потока подсвечена как играющая (по Deezer ID)');
  assert.ok(!isCurrentRow(rows[1], s.queue[s.index]));

  streamedUrls.length = 0;
  await playRows(rows, 1);
  assert.ok(streamedUrls.some((u) => u.endsWith('/tracks/have1/stream-url')));
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 1);
  assert.equal(s.queue.length, 2);
});

test('approaching track end triggers preload+crossfade, then ended() transitions without an extra fetch', async () => {
  streamedUrls.length = 0;
  const tracks = [
    { id: 'ca', title: 'CA' },
    { id: 'cb', title: 'CB' },
  ];
  await player.playQueue(tracks, 0);

  const activeBefore = FakeAudio.instances[0];
  activeBefore.duration = 200;

  const nextEl = FakeAudio.instances[1];
  const playsBeforePreload = nextEl.playCalls;

  activeBefore.currentTime = 195;
  activeBefore.dispatch('timeupdate');
  await new Promise((r) => setTimeout(r, 0));

  assert.ok(streamedUrls.some((u) => u.includes('cb')), 'preload should fetch a signed URL for the next track');
  assert.equal(nextEl.playCalls, playsBeforePreload, 'предзагрузка только буферизует — без play()');
  nextEl.currentTime = 3;

  const fetchCountAfterPreload = streamedUrls.length;
  activeBefore.currentTime = 197;
  activeBefore.dispatch('timeupdate');

  assert.equal(nextEl.playCalls, playsBeforePreload + 1, 'следующий трек стартует ровно в момент фейда, не на предзагрузке');
  assert.equal(nextEl.currentTimeAtPlay, 0, 'и стартует с начала');

  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0, 'index не должен меняться до фактического ended()');

  activeBefore.finish();
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 1, 'ended() при готовом preload должен сразу переключить index');
  assert.equal(streamedUrls.length, fetchCountAfterPreload, 'переход на подготовленный трек не должен делать новый stream-url запрос');
  assert.equal(s.isPlaying, true, "'pause' перед 'ended' не должен показывать паузу — следующий трек играет");

  player.toggle();
  assert.equal(nextEl.paused, true, 'toggle() ставит на паузу играющий трек');
  player.subscribe((v) => (s = v))();
  assert.equal(s.isPlaying, false);
  player.toggle();
  assert.equal(nextEl.paused, false);
});

test('seek moves the shown position at once, not on the next timeupdate', async () => {
  await player.playQueue([{ id: 'sk', title: 'SK' }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('sk'));
  el.duration = 200;
  player.seek(140);
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(el.currentTime, 140);
  assert.equal(s.currentTime, 140, 'полоса не должна на миг вернуться на старое место');
});

test('without crossfade the next track starts right at the end (gapless), with no fetch on ended()', async () => {
  settings.set('crossfade', false);
  try {
    streamedUrls.length = 0;
    await player.playQueue([{ id: 'ga', title: 'GA' }, { id: 'gb', title: 'GB' }], 0);
    const cur = FakeAudio.instances.find((e) => e.src.includes('ga'));
    const other = FakeAudio.instances.find((e) => e !== cur);
    cur.duration = 200;

    cur.currentTime = 192;
    cur.dispatch('timeupdate');
    await new Promise((r) => setTimeout(r, 0));
    assert.ok(other.src.includes('gb'), 'следующий трек загружается заранее');
    const plays = other.playCalls;

    cur.currentTime = 199.997;
    cur.dispatch('timeupdate');
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(other.playCalls, plays + 1, 'следующий трек стартует до ended(), а не после');
    assert.equal(other.currentTimeAtPlay, 0);

    const fetches = streamedUrls.length;
    cur.finish();
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 1);
    assert.equal(s.isPlaying, true);
    assert.equal(streamedUrls.length, fetches, 'на ended() ничего не догружается');
  } finally {
    settings.set('crossfade', true);
  }
});

test('without crossfade, if the timer is late, ended() still switches to the preloaded track', async () => {
  settings.set('crossfade', false);
  try {
    streamedUrls.length = 0;
    await player.playQueue([{ id: 'la', title: 'LA' }, { id: 'lb', title: 'LB' }], 0);
    const cur = FakeAudio.instances.find((e) => e.src.includes('la'));
    const other = FakeAudio.instances.find((e) => e !== cur);
    cur.duration = 200;
    cur.currentTime = 195;
    cur.dispatch('timeupdate');
    await new Promise((r) => setTimeout(r, 0));
    const fetches = streamedUrls.length;
    const plays = other.playCalls;

    cur.finish();
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(other.playCalls, plays + 1);
    assert.equal(s.index, 1);
    assert.equal(streamedUrls.length, fetches);
  } finally {
    settings.set('crossfade', true);
  }
});

test('a play is reported once the track has played 30 s (or half of a short one)', async () => {
  const played = [];
  player.setHooks({ onPlayed: (e) => played.push(e.id) });
  try {
    await player.playQueue([{ id: 'h1', title: 'H1' }, { id: 'h2', title: 'H2' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('h1'));
    el.duration = 200;
    el.currentTime = 10;
    el.dispatch('timeupdate');
    assert.deepEqual(played, []);
    el.currentTime = 31;
    el.dispatch('timeupdate');
    el.currentTime = 40;
    el.dispatch('timeupdate');
    assert.deepEqual(played, ['h1'], 'одно прослушивание — одна запись');

    await player.next();
    const el2 = FakeAudio.instances.find((e) => e.src.includes('h2'));
    el2.duration = 40;
    el2.currentTime = 21;
    el2.dispatch('timeupdate');
    assert.deepEqual(played, ['h1', 'h2']);
  } finally {
    player.setHooks({ onPlayed: null });
  }
});

test('the listened time counts only playback, not seeks, and goes out when the track changes', async () => {
  const sent = [];
  player.setHooks({ onPlayed: () => {}, onListened: (play, ms) => sent.push(ms) });
  try {
    await player.playQueue([{ id: 'l1', title: 'L1' }, { id: 'l2', title: 'L2' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('l1'));
    el.duration = 200;
    el.paused = false;
    for (let t = 0; t <= 40; t += 0.5) {
      el.currentTime = t;
      el.dispatch('timeupdate');
    }
    el.currentTime = 150;
    el.dispatch('timeupdate');
    for (let t = 150.5; t <= 160; t += 0.5) {
      el.currentTime = t;
      el.dispatch('timeupdate');
    }
    assert.deepEqual(sent, [], 'до конца прослушивания — ничего');
    await player.next();
    assert.deepEqual(sent, [50000]);
  } finally {
    player.setHooks({ onPlayed: null, onListened: null });
  }
});

test('a song resumed after the sleep timer is a play of its own, also when it was seeked first', async () => {
  const played = [];
  player.setHooks({ onPlayed: (e) => played.push(e.id) });
  try {
    await player.playQueue([{ id: 'sh1', title: 'SH1' }, { id: 'sh2', title: 'SH2', durationMs: 200000 }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('sh1'));
    el.duration = 200;
    el.currentTime = 40;
    el.dispatch('timeupdate');
    assert.deepEqual(played, ['sh1']);

    player.setSleepTimer('track');
    el.finish();
    player.seek(50);
    await player.toggle();
    const el2 = FakeAudio.instances.findLast((e) => e.src.includes('sh2'));
    el2.duration = 200;
    el2.currentTime = 90;
    el2.dispatch('timeupdate');
    assert.deepEqual(played, ['sh1', 'sh2']);
  } finally {
    player.setHooks({ onPlayed: null });
  }
});

test('playing the last song again after the queue ended is a new play', async () => {
  const played = [];
  player.setHooks({ onPlayed: (e) => played.push(e.id) });
  try {
    await player.playQueue([{ id: 'again1', title: 'Again' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('again1'));
    el.duration = 200;
    el.currentTime = 40;
    el.dispatch('timeupdate');
    el.finish();
    await new Promise((r) => setTimeout(r, 0));
    player.toggle();
    el.currentTime = 40;
    el.dispatch('timeupdate');
    assert.deepEqual(played, ['again1', 'again1']);
  } finally {
    player.setHooks({ onPlayed: null });
  }
});

test('a scrobble goes out at half the track or 4 minutes, never for a track of 30 s or less', async () => {
  const scrobbled = [];
  player.setHooks({ onScrobble: (e, startedAt) => scrobbled.push([e.id, startedAt]) });
  try {
    await player.playQueue([{ id: 's1', title: 'S1' }, { id: 's2', title: 'S2' }, { id: 's3', title: 'S3' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('s1'));
    el.duration = 600;
    el.currentTime = 239;
    el.dispatch('timeupdate');
    assert.deepEqual(scrobbled, []);
    el.currentTime = 241;
    const now = Math.round(Date.now() / 1000);
    el.dispatch('timeupdate');
    el.currentTime = 300;
    el.dispatch('timeupdate');
    assert.equal(scrobbled.length, 1, 'одно прослушивание — один скроббл');
    assert.ok(Math.abs(scrobbled[0][1] - (now - 241)) <= 1, 'время — начало трека');

    await player.next();
    const el2 = FakeAudio.instances.find((e) => e.src.includes('s2'));
    el2.duration = 30;
    el2.currentTime = 29;
    el2.dispatch('timeupdate');
    assert.equal(scrobbled.length, 1, '30 с и короче Last.fm не считает');

    await player.next();
    const el3 = FakeAudio.instances.find((e) => e.src.includes('s3'));
    el3.duration = 120;
    el3.currentTime = 61;
    el3.dispatch('timeupdate');
    assert.deepEqual(scrobbled.map(([id]) => id), ['s1', 's3']);
  } finally {
    player.setHooks({ onScrobble: null });
  }
});

test('autoplay is off by default; when on, it continues an ended queue, and switching it off drops its picks', async () => {
  const asked = [];
  player.setHooks({
    autoplay: async (last) => {
      asked.push(last.id);
      return [{ id: 'ap1', title: 'AP1' }, { id: 'ap2', title: 'AP2' }];
    },
  });
  const wait = () => new Promise((r) => setTimeout(r, 10));
  let s;
  try {
    await player.playQueue([{ id: 'q1', title: 'Q1' }], 0);
    player.subscribe((v) => (s = v))();
    assert.equal(player.canGoNext(s), false, 'по умолчанию выключено');
    FakeAudio.instances.find((e) => e.src.includes('q1')).finish();
    await wait();
    assert.deepEqual(asked, []);

    settings.set('autoplay', true);
    await player.playQueue([{ id: 'q2', title: 'Q2' }], 0);
    player.subscribe((v) => (s = v))();
    assert.equal(player.canGoNext(s), true);
    FakeAudio.instances.find((e) => e.src.includes('q2')).finish();
    await wait();
    player.subscribe((v) => (s = v))();
    assert.deepEqual(asked, ['q2']);
    assert.deepEqual(s.queue.map((e) => e.id), ['q2', 'ap1', 'ap2']);
    assert.equal(s.index, 1, 'играет первое подобранное');
    assert.equal(s.queue[1].autoplay, true);

    settings.set('autoplay', false);
    player.subscribe((v) => (s = v))();
    assert.deepEqual(s.queue.map((e) => e.id), ['q2', 'ap1'], 'играющее остаётся, остальное подобранное убирается');
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('the queue survives a reload: same track, paused, resumes from the saved spot', async () => {
  await player.playQueue(
    [
      { id: 'r1', title: 'R1', durationMs: 200000, source: { url: 'one-time' } },
      { id: 'r2', title: 'R2', durationMs: 180000 },
    ],
    1,
  );
  player.seek(77);
  for (const fn of windowListeners.pagehide || []) fn();

  const { player: reloaded } = await import('../src/lib/stores/player.js?reload');
  let s;
  reloaded.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.id), ['r1', 'r2']);
  assert.equal(s.index, 1);
  assert.equal(s.currentTime, 77);
  assert.equal(s.duration, 180);
  assert.equal(s.isPlaying, false);
  assert.equal(s.queue[0].source, undefined, 'одноразовая ссылка не сохраняется');

  await reloaded.toggle();
  const el = FakeAudio.instances.findLast((e) => e.src.includes('r2'));
  el.dispatch('loadedmetadata');
  assert.equal(el.currentTime, 77, 'продолжает с того же места');
  assert.equal(el.paused, false);
});

test('while a song plays only its position is saved, not the whole queue again', async () => {
  const { loadSavedQueue } = await import('../src/lib/stores/player/persist.js');
  await player.playQueue([{ id: 'sv1', title: 'SV1' }, { id: 'sv2', title: 'SV2' }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('sv1'));
  const written = [];
  const setItem = localStorage.setItem;
  const realNow = Date.now;
  localStorage.setItem = (k, v) => {
    written.push(k);
    setItem(k, v);
  };
  try {
    Date.now = () => realNow() + 6000;
    el.currentTime = 33;
    el.dispatch('timeupdate');
    assert.deepEqual(written, ['kaikku_queue_pos']);
    assert.equal(loadSavedQueue().time, 33);

    await player.next();
    assert.ok(!written.includes('kaikku_queue'), 'смена трека — тоже только позиция');
    assert.equal(loadSavedQueue().index, 1);

    player.addToQueue({ id: 'sv3', title: 'SV3' });
    assert.ok(written.includes('kaikku_queue'), 'очередь изменилась — пишется она');
    assert.deepEqual(loadSavedQueue().queue.map((e) => e.id), ['sv1', 'sv2', 'sv3']);
  } finally {
    Date.now = realNow;
    localStorage.setItem = setItem;
  }
});

test('patchEntry fills in a queue entry in place (e.g. all artists of the playing song)', async () => {
  let started = [];
  player.setHooks({ onTrackStart: (e) => started.push(e.id) });
  try {
    await player.playQueue([{ id: 'pe1', title: 'PE1', artist: 'A', artists: [{ name: 'A' }] }], 0);
    assert.deepEqual(started, ['pe1'], 'хук зовётся, когда трек стал текущим');
    let s;
    player.subscribe((v) => (s = v))();
    const entry = s.queue[0];
    const before = s.queue;
    player.patchEntry(entry, { artist: 'A, B', artists: [{ name: 'A' }, { name: 'B' }] });
    player.subscribe((v) => (s = v))();
    assert.notEqual(s.queue, before, 'новый массив — подписчики перерисуются');
    assert.equal(s.queue[0], entry);
    assert.equal(s.queue[0].artist, 'A, B');
  } finally {
    player.setHooks({ onTrackStart: null });
  }
});

test('"add to queue" goes after songs queued by hand but before autoplay picks', async () => {
  settings.set('autoplay', true);
  player.setHooks({ autoplay: async () => [{ id: 'auto1', title: 'A1' }, { id: 'auto2', title: 'A2' }] });
  try {
    await player.playQueue([{ id: 'base', title: 'Base' }], 0);
    await player.next();
    let s;
    player.subscribe((v) => (s = v))();
    assert.deepEqual(s.queue.map((e) => e.id), ['base', 'auto1', 'auto2']);

    await player.addToQueue({ id: 'mine1', title: 'M1' });
    await player.addToQueue({ id: 'mine2', title: 'M2' });
    player.subscribe((v) => (s = v))();
    assert.deepEqual(s.queue.map((e) => e.id), ['base', 'auto1', 'mine1', 'mine2', 'auto2']);
    assert.equal(s.index, 1, 'играющий трек не меняется');
    assert.equal(player.canGoNext(s, false), true, 'дальше — своё, даже без автовоспроизведения');
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('playingContext tells where the playing song was started from', async () => {
  const { playRows, playingContext, isContext } = await import('../src/lib/library.js');
  const { get } = await import('svelte/store');
  await playRows([{ deezerId: '1', title: 'A' }, { deezerId: '2', title: 'B' }], 0, { kind: 'album', id: '9' });
  const ctx = get(playingContext);
  assert.equal(isContext(ctx, 'album', '9'), true);
  assert.equal(isContext(ctx, 'album', '8'), false, 'другой альбом не играет');
  assert.equal(isContext(ctx, 'playlist', '9'), false);

  await player.addToQueue({ deezerId: '3', title: 'Queued by hand' });
  await player.jumpTo(2);
  assert.equal(get(playingContext), null, 'добавленное вручную — ни из какого места');
});

test('a song removed from a playlist no longer counts as playing from it', async () => {
  const { playRows, playingContext, isContext, syncContext } = await import('../src/lib/library.js');
  const { get } = await import('svelte/store');
  const ctx = { kind: 'playlist', id: '5' };
  const rows = [{ deezerId: '1', title: 'A' }, { deezerId: '2', title: 'B' }, { deezerId: '3', title: 'C' }];
  await playRows(rows, 0, ctx);

  syncContext('playlist', '6', []);
  assert.equal(isContext(get(playingContext), 'playlist', '5'), true, 'другой плейлист очередь не трогает');

  syncContext('playlist', '5', rows.slice(1));
  assert.equal(get(playingContext), null, 'играющий трек убран — кнопка плейлиста не «играет»');
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue[0].deezerId, '1', 'трек доигрывает');
  assert.deepEqual(s.queue.map((e) => e.context), [null, ctx, ctx], 'остальные всё ещё из плейлиста');
  await player.toggle();
  await player.toggle();
  assert.equal(get(playingContext), null);
});

test('a card that cannot be played says why', async () => {
  const { playAlbum, playOrSay } = await import('../src/lib/library.js');
  const { toasts } = await import('../src/lib/stores/toast.js');
  const { get } = await import('svelte/store');
  toasts.set(null);
  await playOrSay(() => playAlbum('withdrawn'));
  assert.deepEqual([get(toasts).text, get(toasts).kind], ['not found', 'error']);
});

test('an unliked song no longer counts as playing from Liked', async () => {
  const { playRows, playingContext, isContext } = await import('../src/lib/library.js');
  const { likedIds, toggleLike, loadCollection } = await import('../src/lib/stores/collection.js');
  const { get } = await import('svelte/store');
  const LIKED = { kind: 'liked', id: '' };
  await playRows([{ deezerId: 'l1', title: 'A' }, { deezerId: 'l2', title: 'B' }, { deezerId: 'l3', title: 'C' }], 0, LIKED);
  serverLiked.splice(0, Infinity, 'l1', 'l2', 'l3');
  await loadCollection();

  failingUnlikes.add('l1');
  await toggleLike('l1');
  failingUnlikes.clear();
  assert.equal(get(likedIds).has('l1'), true, 'сервер отказал — лайк вернулся');
  assert.equal(isContext(get(playingContext), 'liked'), true, 'и трек всё ещё из Любимых');

  await toggleLike('l1');
  assert.equal(get(playingContext), null, 'лайк снят — карточка Любимых не «играет»');
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue[0].deezerId, 'l1', 'трек доигрывает');
  assert.deepEqual(s.queue.map((e) => e.context), [null, LIKED, LIKED], 'остальные всё ещё из Любимых');

  serverLiked.splice(0, Infinity, 'l3');
  await loadCollection();
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.context), [null, null, LIKED], 'после загрузки медиатеки — по лайкам с сервера');
});

test('the old and the new version of a reissued song are liked and unliked together', async () => {
  const { likedIds, toggleLike, loadCollection } = await import('../src/lib/stores/collection.js');
  const { get } = await import('svelte/store');
  const before = [...serverLiked];
  Object.assign(serverSuccessors, { old1: 'fresh', old2: 'fresh', other: 'elsewhere' });
  serverLiked.splice(0);
  await loadCollection();

  await toggleLike('old1');
  assert.deepEqual([...get(likedIds)].sort(), ['fresh', 'old1', 'old2']);
  failingUnlikes.add('fresh');
  await toggleLike('fresh');
  failingUnlikes.clear();
  assert.deepEqual([...get(likedIds)].sort(), ['fresh', 'old1', 'old2'], 'a refused unlike comes back for every version');
  await toggleLike('fresh');
  assert.equal(get(likedIds).size, 0);

  for (const id of Object.keys(serverSuccessors)) delete serverSuccessors[id];
  serverLiked.push(...before);
  await loadCollection();
});

test('an unliked song no longer counts as playing from the liked songs of its artist', async () => {
  const { playRows, playingContext, isContext } = await import('../src/lib/library.js');
  const { toggleLike, loadCollection } = await import('../src/lib/stores/collection.js');
  const { get } = await import('svelte/store');
  const ctx = { kind: 'liked', id: '27', title: 'Liked Songs by X' };
  await playRows([{ deezerId: 'al1', title: 'A' }, { deezerId: 'al2', title: 'B' }], 0, ctx);
  serverLiked.splice(0, Infinity, 'al1', 'al2');
  await loadCollection();
  assert.equal(isContext(get(playingContext), 'liked', '27'), true);
  assert.equal(isContext(get(playingContext), 'liked'), false, 'all liked songs are another place');

  await toggleLike('al1');
  let s;
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.context), [null, ctx]);
});

test('"play next" goes right after the playing song, in the order songs were added', async () => {
  await player.playQueue([{ id: 'n1', title: 'N1' }, { id: 'n2', title: 'N2' }, { id: 'n3', title: 'N3' }], 0);
  await player.playNext({ id: 'pn1', title: 'PN1' });
  await player.playNext({ id: 'pn2', title: 'PN2' });
  await player.addToQueue({ id: 'q1', title: 'Q1' });
  let s;
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.id), ['n1', 'pn1', 'pn2', 'n2', 'n3', 'q1']);
  assert.equal(s.index, 0);

  await player.next();
  await player.playNext({ id: 'pn3', title: 'PN3' });
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.id), ['n1', 'pn1', 'pn2', 'pn3', 'n2', 'n3', 'q1']);
});

test('sleep timer "end of track": the queue stops after this song and the next one waits paused', async () => {
  await player.playQueue([{ id: 'sl1', title: 'SL1' }, { id: 'sl2', title: 'SL2', durationMs: 90000 }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('sl1'));
  const other = FakeAudio.instances.find((e) => e !== el);
  el.duration = 200;
  player.setSleepTimer('track');
  el.currentTime = 195;
  el.dispatch('timeupdate');
  await new Promise((r) => setTimeout(r, 0));
  assert.ok(!other.src.includes('sl2'), 'следующий трек не готовится');

  el.finish();
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.sleep, null, 'таймер сработал и выключился');
  assert.equal(s.index, 1, 'следующий трек выбран');
  assert.equal(s.isPlaying, false, '…но не играет');
  assert.equal(s.duration, 90);

  await player.prev();
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0);
});

test('sleep timer in minutes fades out and pauses; switching it off cancels it', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const realNow = Date.now;
  try {
    await player.playQueue([{ id: 'sm1', title: 'SM1' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('sm1'));
    player.setSleepTimer(15);
    let s;
    player.subscribe((v) => (s = v))();
    assert.ok(s.sleep.at > realNow() + 14 * 60000);

    player.setSleepTimer(null);
    t.mock.timers.tick(16 * 60000);
    assert.equal(el.paused, false, 'выключенный таймер ничего не делает');

    player.setSleepTimer(30);
    Date.now = () => realNow() + 31 * 60000;
    el.dispatch('timeupdate');
    player.subscribe((v) => (s = v))();
    assert.equal(s.sleep, null);
    assert.equal(el.paused, false, 'сначала затухание');
    t.mock.timers.tick(3000);
    assert.equal(el.paused, true, 'потом пауза');
  } finally {
    Date.now = realNow;
  }
});

test('a song picked while the sleep timer fades out keeps playing', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const realNow = Date.now;
  try {
    await player.playQueue([{ id: 'sf1', title: 'SF1' }, { id: 'sf2', title: 'SF2' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('sf1'));
    player.setSleepTimer(30);
    Date.now = () => realNow() + 31 * 60000;
    el.dispatch('timeupdate');
    await player.next();
    const el2 = FakeAudio.instances.find((e) => e.src.includes('sf2'));
    t.mock.timers.tick(3000);
    assert.equal(el2.paused, false, 'включённый после этого трек не останавливается');
  } finally {
    Date.now = realNow;
  }
});

test('the sleep timer stops the music also when it goes off in the last seconds of a song', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const realNow = Date.now;
  try {
    await player.playQueue([{ id: 'se1', title: 'SE1' }, { id: 'se2', title: 'SE2', durationMs: 90000 }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('se1'));
    const other = FakeAudio.instances.find((e) => e !== el);
    el.duration = 200;
    el.currentTime = 198;
    player.setSleepTimer(30);
    Date.now = () => realNow() + 31 * 60000;
    streamedUrls.length = 0;
    el.dispatch('timeupdate');
    await new Promise((r) => setImmediate(r));
    assert.ok(!streamedUrls.some((u) => u.includes('se2')), 'следующий трек не готовится');

    el.finish();
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.isPlaying, false);
    assert.equal(s.index, 1, 'следующий трек ждёт на паузе');
    t.mock.timers.tick(3000);
    assert.equal(other.paused, true);
    assert.ok(!streamedUrls.some((u) => u.includes('se2')));
  } finally {
    Date.now = realNow;
  }
});

test('a song played from search continues with similar songs, not the next search result', async () => {
  const { playWithSimilar } = await import('../src/lib/library.js');
  radioTracks['77'] = [
    { id: '7701', title: 'Similar 1', artist: 'X', artist_id: '78' },
    { id: '7700', title: 'The searched song again', artist: 'A', artist_id: '77' },
    { id: '7702', title: 'Similar 2', artist: 'Y', artist_id: '79' },
  ];
  await playWithSimilar({ deezerId: '7700', title: 'Searched', artists: [{ id: '77', name: 'A', href: '/artist/77' }] });
  let s;
  player.subscribe((v) => (s = v))();
  assert.deepEqual(s.queue.map((e) => e.deezerId), ['7700', '7701', '7702'], 'сам трек, потом похожие без повтора');
  assert.equal(s.index, 0);
  assert.equal(s.queue[1].autoplay, undefined, 'это не автовоспроизведение: не пропадёт, если его выключить');
});

test('the next song is prepared at least 10 s before the end, earlier for a long crossfade', async () => {
  const prepared = async (fade, remaining) => {
    settings.set('crossfade', fade > 0);
    if (fade > 0) settings.set('crossfadeSeconds', fade);
    streamedUrls.length = 0;
    await player.playQueue([{ id: `pa${fade}${remaining}`, title: 'A' }, { id: `pb${fade}${remaining}`, title: 'B' }], 0);
    const s = (() => { let v; player.subscribe((x) => (v = x))(); return v; })();
    const el = FakeAudio.instances.find((e) => e.src.includes(s.queue[0].id));
    el.duration = 200;
    el.currentTime = 200 - remaining;
    el.dispatch('timeupdate');
    await new Promise((r) => setTimeout(r, 0));
    return streamedUrls.some((u) => u.includes(`pb${fade}${remaining}`));
  };
  try {
    assert.equal(await prepared(2, 10), true, 'короткий переход — всё равно за 10 с');
    assert.equal(await prepared(2, 11), false);
    assert.equal(await prepared(12, 16), true, 'переход 12 с — за 16 с');
    assert.equal(await prepared(0, 10), true, 'без кроссфейда — за 10 с');
  } finally {
    settings.set('crossfade', true);
    settings.set('crossfadeSeconds', 4);
  }
});

test('select: subscribers hear only about their part, not every position tick', async () => {
  const { select } = await import('../src/lib/stores/player.js');
  const { writable } = await import('svelte/store');
  const entry = { title: 'A' };
  const s = writable({ queue: [entry], index: 0, isPlaying: false, currentTime: 0 });
  const now = select(s, (x) => [x.queue, x.index], (x) => x.queue[x.index] ?? null);
  const playing = select(s, (x) => [x.isPlaying]);
  const seenNow = [];
  const seenPlaying = [];
  const offNow = now.subscribe((v) => seenNow.push(v));
  const offPlaying = playing.subscribe((v) => seenPlaying.push(v));
  for (let t = 1; t <= 10; t++) s.update((x) => ({ ...x, currentTime: t }));
  assert.deepEqual(seenNow, [entry]);
  assert.deepEqual(seenPlaying, [false]);
  s.update((x) => ({ ...x, isPlaying: true }));
  assert.deepEqual(seenPlaying, [false, true]);
  assert.equal(seenNow.length, 1);
  s.update((x) => ({ ...x, queue: [...x.queue] }));
  assert.equal(seenNow.length, 2);
  s.update((x) => ({ ...x, index: 1 }));
  assert.deepEqual(seenNow.at(-1), null);
  offNow();
  offPlaying();
});

test('queueState: the queue lists hear about the queue and modes, not about position ticks', async () => {
  const { queueState } = await import('../src/lib/stores/player.js');
  await player.playQueue([{ id: 'qs1', title: 'QS1' }, { id: 'qs2', title: 'QS2' }], 0);
  const seen = [];
  const stop = queueState.subscribe((q) => seen.push(q));
  try {
    const el = FakeAudio.instances.find((e) => e.src.includes('qs1'));
    for (const t of [1, 2, 3]) {
      el.currentTime = t;
      el.dispatch('timeupdate');
    }
    assert.equal(seen.length, 1, 'тики позиции не доходят');

    await player.next();
    assert.equal(seen.at(-1).index, 1);
    player.cycleRepeat();
    assert.equal(seen.at(-1).repeat, 'all');
    player.cycleRepeat();
    player.cycleRepeat();
    assert.equal(seen.at(-1).repeat, 'off');
    assert.deepEqual(seen.at(-1).queue.map((e) => e.id), ['qs1', 'qs2']);
  } finally {
    stop();
  }
});

test('a late answer for an earlier song does not replace the song picked after it', async () => {
  let release;
  held.set('late1', new Promise((r) => (release = r)));
  try {
    const first = player.playQueue([{ id: 'late1', title: 'Late' }, { id: 'quick2', title: 'Quick' }], 0);
    await new Promise((r) => setTimeout(r, 0));
    await player.jumpTo(1);
    const el = FakeAudio.instances.find((e) => e.src.includes('quick2'));
    assert.ok(el, 'второй трек играет сразу');
    release();
    await first;
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 1);
    assert.ok(el.src.includes('quick2'), 'запоздавшая ссылка не перебивает выбранный трек');
    assert.ok(!FakeAudio.instances.some((e) => e.src.includes('late1')), 'и не играет нигде');
  } finally {
    held.delete('late1');
  }
});

const missing = (id) => ({ id: null, deezerId: id, title: id });

test('a song the server has no link for says so, stops loading, and the previous one goes quiet', async () => {
  const { toasts } = await import('../src/lib/stores/toast.js');
  failingLinks.add('nf1');
  try {
    await player.playQueue([{ id: 'okA', title: 'Fine' }], 0);
    const before = FakeAudio.instances.find((e) => e.src.includes('okA'));
    await player.playQueue([{ id: null, deezerId: 'nf1', title: 'Nowhere' }], 0);
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.isLoading, false, 'без вечной загрузки');
    assert.ok(s.error);
    let shown;
    toasts.subscribe((v) => (shown = v))();
    assert.equal(shown?.kind, 'error');
    assert.match(shown.text, /Nowhere/);
    assert.equal(before.paused, true, 'прежний трек не звучит под новым названием');
  } finally {
    failingLinks.delete('nf1');
  }
});

test('when the next song fails on its own, the player moves on — at most three in a row', async () => {
  for (const id of ['nf2', 'nf3', 'nf4', 'nf5', 'nf6', 'nf7']) failingLinks.add(id);
  const wait = () => new Promise((r) => setTimeout(r, 10));
  try {
    await player.playQueue([{ id: 'sA', title: 'A' }, missing('nf2'), missing('nf3'), { id: 'sD', title: 'D' }], 0);
    FakeAudio.instances.find((e) => e.src.includes('sA')).finish();
    await wait();
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 3, 'два несыгравших пропущены');
    assert.ok(FakeAudio.instances.some((e) => e.src.includes('sD') && !e.paused));

    await player.playQueue([{ id: 'sB', title: 'B' }, missing('nf4'), missing('nf5'), missing('nf6'), missing('nf7'), { id: 'sE', title: 'E' }], 0);
    FakeAudio.instances.find((e) => e.src.includes('sB')).finish();
    await wait();
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 4);
    assert.equal(s.isPlaying, false);
    assert.ok(!FakeAudio.instances.some((e) => e.src.includes('sE')));
  } finally {
    for (const id of ['nf2', 'nf3', 'nf4', 'nf5', 'nf6', 'nf7']) failingLinks.delete(id);
  }
});

test('a song clicked by hand that fails stays put; Play on an album skips to what plays', async () => {
  const { playRows } = await import('../src/lib/library.js');
  failingLinks.add('nf8');
  const wait = () => new Promise((r) => setTimeout(r, 10));
  try {
    await player.playQueue([missing('nf8'), { id: 'sF', title: 'F' }], 0);
    await wait();
    let s;
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 0, 'остаётся на выбранном, с сообщением');
    assert.ok(!FakeAudio.instances.some((e) => e.src.includes('sF')));

    await playRows([{ deezerId: 'nf8', title: 'First' }, { libraryTrackId: 'sG', deezerId: 'g2', title: 'Second' }], 0, { kind: 'album', id: '5' }, { chosen: false });
    await wait();
    player.subscribe((v) => (s = v))();
    assert.equal(s.index, 1);
    assert.ok(FakeAudio.instances.some((e) => e.src.includes('sG') && !e.paused));
  } finally {
    failingLinks.delete('nf8');
  }
});

test('logging out stops the music and forgets the queue, also after a reload', async () => {
  await player.playQueue([{ id: 'lo1', title: 'LO1' }, { id: 'lo2', title: 'LO2' }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('lo1'));
  assert.ok(localStorage.getItem('kaikku_queue'));
  player.clear();
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.queue.length, 0);
  assert.equal(s.index, -1);
  assert.equal(el.paused, true, 'аудио живёт вне страницы — его надо остановить');
  assert.equal(localStorage.getItem('kaikku_queue'), null, 'следующий вход не увидит чужую очередь');
  assert.equal(localStorage.getItem('kaikku_queue_pos'), null);
});

test('a library song whose file the server removed plays again through Deezer', async () => {
  streamedUrls.length = 0;
  const entry = { id: 'evicted1', deezerId: 'dzEv', title: 'Old favorite' };
  await player.playQueue([entry], 0);
  assert.ok(streamedUrls.some((u) => u.endsWith('/stream/deezer/dzEv/url')), 'после 404 — поток через Deezer');
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.error, null);
  assert.equal(entry.id, null, 'старый id медиатеки забыт');
});

test('a song not found on YouTube says why it is skipped', async () => {
  const { toasts } = await import('../src/lib/stores/toast.js');
  notFoundLinks.add('nfY');
  try {
    await player.playQueue([{ id: null, deezerId: 'nfY', title: 'Rare B-side' }], 0);
    let shown;
    toasts.subscribe((v) => (shown = v))();
    assert.equal(shown?.kind, 'error');
    assert.match(shown.text, /Rare B-side/);
    assert.match(shown.text, /YouTube/);
  } finally {
    notFoundLinks.delete('nfY');
  }
});

test('the lock screen knows whether music plays and gets the cover in several sizes', async () => {
  await player.playQueue([{ id: 'ms1', title: 'Lock', coverUrl: '/media/covers/x/y.jpg' }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('ms1'));
  el.play();
  assert.equal(mediaSession.playbackState, 'playing');
  assert.deepEqual(mediaSession.metadata.artwork.map((a) => a.sizes), ['200x200', '300x300', '640x640']);
  el.pause();
  assert.equal(mediaSession.playbackState, 'paused');
});

test('the lock screen shows a pause when the queue or the sleep timer ends the music', async () => {
  await player.playQueue([{ id: 'ls1', title: 'LS1' }], 0);
  const el = FakeAudio.instances.find((e) => e.src.includes('ls1'));
  el.play();
  assert.equal(mediaSession.playbackState, 'playing');
  el.finish();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(mediaSession.playbackState, 'paused');

  await player.playQueue([{ id: 'ls2', title: 'LS2' }, { id: 'ls3', title: 'LS3' }], 0);
  const el2 = FakeAudio.instances.find((e) => e.src.includes('ls2'));
  el2.play();
  assert.equal(mediaSession.playbackState, 'playing');
  player.setSleepTimer('track');
  el2.finish();
  assert.equal(mediaSession.playbackState, 'paused');
});

test('the system player gets the position on jumps, not on every tick', async () => {
  const sent = [];
  mediaSession.setPositionState = (p) => sent.push(p.position);
  try {
    await player.playQueue([{ id: 'pos1', title: 'Pos' }], 0);
    const el = FakeAudio.instances.find((e) => e.src.includes('pos1'));
    el.duration = 200;
    el.currentTime = 0;
    el.play();
    el.dispatch('playing');
    for (const time of [12, 12.25, 12.5, 12.75]) {
      el.currentTime = time;
      el.dispatch('timeupdate');
    }
    el.currentTime = 90;
    el.dispatch('seeked');
    assert.deepEqual(sent, [0, 90]);
  } finally {
    mediaSession.setPositionState = () => {};
  }
});

test('a swipe back always goes to the previous song, the button restarts after 3 s', async () => {
  await player.playQueue([{ id: 'sw1', title: 'A' }, { id: 'sw2', title: 'B' }], 1);
  const el = FakeAudio.instances.find((e) => e.src.includes('sw2'));
  el.currentTime = 10;
  await player.prev();
  let s;
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 1, 'кнопка — сначала');
  el.currentTime = 10;
  await player.prev({ always: true });
  player.subscribe((v) => (s = v))();
  assert.equal(s.index, 0, 'свайп — к предыдущему');
});

const stateOf = () => {
  let s;
  player.subscribe((v) => (s = v))();
  return s;
};
const pass = (ms = 0) => new Promise((r) => setTimeout(r, ms));
const elementWith = (id) => FakeAudio.instances.find((e) => e.src.includes(id));

test('a song skipped to is not counted as played while its link is on the way', async () => {
  settings.set('crossfade', false);
  const played = [];
  player.setHooks({ onPlayed: (e) => played.push(e.id) });
  let release;
  held.set('skip2', new Promise((r) => (release = r)));
  try {
    await player.playQueue([{ id: 'skip1', title: 'One' }, { id: 'skip2', title: 'Two' }, { id: 'skip3', title: 'Three' }], 0);
    const el = elementWith('skip1');
    el.duration = 200;
    el.currentTime = 100;
    el.dispatch('timeupdate');
    const going = player.next();
    await pass();
    el.currentTime = 101;
    el.dispatch('timeupdate');
    assert.deepEqual(played, ['skip1']);
    assert.equal(stateOf().currentTime, 0, 'the new song shows its own position');
    assert.equal(player.position(), 0);

    el.dispatch('ended');
    await pass();
    assert.equal(stateOf().index, 1, 'the end of the old song does not move past the chosen one');
    release();
    await going;
    assert.ok(el.src.includes('skip2'));
  } finally {
    held.delete('skip2');
    player.setHooks({ onPlayed: null });
  }
});

test('a song goes on from where its link broke, and the song picked after it starts from zero', async () => {
  settings.set('crossfade', false);
  await player.playQueue([{ id: 'spot1', title: 'One' }, { id: 'spot2', title: 'Two' }], 0);
  const el = elementWith('spot1');
  el.duration = 200;
  el.currentTime = 90;
  el.dispatch('timeupdate');
  el.dispatch('error');
  await pass(5);
  el.currentTime = 0;
  el.dispatch('timeupdate');
  assert.equal(stateOf().currentTime, 90, 'the bar does not jump to zero while the song loads again');
  el.dispatch('loadedmetadata');
  assert.equal(el.currentTime, 90);

  el.dispatch('playing');
  el.dispatch('error');
  await pass(5);
  await player.next();
  el.currentTime = 0;
  el.dispatch('loadedmetadata');
  assert.equal(el.currentTime, 0);
});

test('a seek made while the link is on the way is kept', async () => {
  let release;
  held.set('seek1', new Promise((r) => (release = r)));
  try {
    const going = player.playQueue([{ id: 'seek1', title: 'One' }], 0);
    await pass();
    player.seek(42);
    release();
    await going;
    const el = elementWith('seek1');
    el.currentTime = 0;
    el.dispatch('loadedmetadata');
    assert.equal(el.currentTime, 42);
  } finally {
    held.delete('seek1');
  }
});

test('Play after a song failed to start tries that song again, not the one before it', async () => {
  settings.set('crossfade', false);
  failingLinks.add('again2');
  try {
    await player.playQueue([{ id: 'again1', title: 'Before' }, missing('again2')], 0);
    const el = elementWith('again1');
    el.currentTime = 120;
    el.dispatch('timeupdate');
    await player.jumpTo(1);
    assert.equal(stateOf().isPlaying, false);
    el.dispatch('timeupdate');
    assert.equal(stateOf().currentTime, 0, 'the position of the song before does not leak in');

    failingLinks.delete('again2');
    await player.toggle();
    assert.ok(el.src.includes('again2'));
    assert.equal(stateOf().isPlaying, true);
    el.currentTime = 0;
    el.dispatch('loadedmetadata');
    assert.equal(el.currentTime, 0);
  } finally {
    failingLinks.delete('again2');
  }
});

test('pause pressed while a link is on the way keeps the song from starting', async () => {
  settings.set('crossfade', false);
  let release;
  held.set('calm2', new Promise((r) => (release = r)));
  try {
    await player.playQueue([{ id: 'calm1', title: 'One' }, { id: 'calm2', title: 'Two' }], 0);
    const el = elementWith('calm1');
    const going = player.next();
    await pass();
    player.pause();
    release();
    await going;
    assert.equal(stateOf().isPlaying, false);
    assert.equal(stateOf().isLoading, false);
    assert.equal(el.paused, true);
    assert.equal(mediaSession.playbackState, 'paused');

    await player.toggle();
    assert.ok(el.src.includes('calm2'));
    assert.equal(stateOf().isPlaying, true);
  } finally {
    held.delete('calm2');
  }
});

test('a press on a page does not cancel a song on its way, the button of the player does', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const press = async (id, wait, options) => {
    let release;
    held.set(id, new Promise((r) => (release = r)));
    const going = player.playQueue([{ id, title: id }], 0);
    await pass();
    t.mock.timers.tick(wait);
    player.toggle(options);
    release();
    await going;
    held.delete(id);
    return stateOf().isPlaying;
  };
  assert.equal(await press('tap1', 300), true);
  assert.equal(await press('tap2', 1500), true);
  assert.equal(await press('tap3', 300, { cancel: true }), true, 'a double tap');
  assert.equal(await press('tap4', 1500, { cancel: true }), false);
  assert.equal(mediaSession.metadata.title, 'tap4', 'the lock screen names the song that Play will start');
});

test('a double tap does not pause a song whose link is in but whose sound is not', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  await player.playQueue([{ id: 'tap5', title: 'Before' }], 0);
  const el = elementWith('tap5');
  const play = el.play;
  let sound;
  el.play = function () {
    play.call(this);
    return new Promise((r) => (sound = r));
  };
  const going = player.playQueue([{ id: 'tap6', title: 'Next' }], 0);
  await pass(5);
  el.play = play;
  player.toggle();
  assert.equal(el.paused, false);
  sound();
  await going;
  player.toggle();
  assert.equal(el.paused, true);
});

test('a paused song whose stream breaks stays paused, and Play goes on from the same spot', async () => {
  settings.set('crossfade', false);
  await player.playQueue([{ id: 'rest1', title: 'One' }, { id: 'rest2', title: 'Two' }], 0);
  const el = elementWith('rest1');
  el.duration = 200;
  el.currentTime = 50;
  el.dispatch('timeupdate');
  player.toggle();
  const asked = streamedUrls.length;
  el.dispatch('error');
  await pass(5);
  assert.equal(streamedUrls.length, asked);
  assert.equal(stateOf().isPlaying, false);
  assert.equal(stateOf().index, 0);

  await player.toggle();
  assert.equal(streamedUrls.length, asked + 1);
  el.currentTime = 0;
  el.dispatch('loadedmetadata');
  assert.equal(el.currentTime, 50);
  assert.equal(stateOf().isPlaying, true);
});

const withFetch = async (fake, run) => {
  const real = global.fetch;
  global.fetch = fake;
  try {
    await run();
  } finally {
    global.fetch = real;
  }
};
const noNetwork = async () => {
  throw new TypeError('Failed to fetch');
};
const apiRestarting = async () => ({ headers: new Headers(), ok: false, status: 502, json: async () => JSON.parse('<html>') });
const networkIsBack = () => windowListeners.online.forEach((back) => back());

test('a connection lost between songs is waited out on the same song', async () => {
  settings.set('crossfade', false);
  for (const [name, outage] of [['net', noNetwork], ['api', apiRestarting]]) {
    await player.playQueue([1, 2, 3, 4, 5, 6].map((n) => ({ id: `${name}${n}`, title: `${name}${n}` })), 0);
    const el = elementWith(`${name}1`);
    await withFetch(outage, async () => {
      el.finish();
      await pass(20);
    });
    assert.equal(stateOf().index, 1, 'no song is skipped');
    assert.equal(stateOf().isPlaying, false);
    assert.equal(stateOf().isLoading, true);
    assert.equal(stateOf().error, null);

    networkIsBack();
    await pass(5);
    assert.equal(stateOf().index, 1);
    assert.ok(el.src.includes(`${name}2`));
    assert.equal(stateOf().isPlaying, true);
  }
});

test('pausing while the player waits for the connection keeps it quiet', async () => {
  await player.playQueue([{ id: 'hush1', title: 'One' }, { id: 'hush2', title: 'Two' }], 0);
  const el = elementWith('hush1');
  await withFetch(noNetwork, async () => {
    el.finish();
    await pass(10);
  });
  player.pause();
  assert.equal(stateOf().isLoading, false);
  assert.equal(mediaSession.playbackState, 'paused');
  networkIsBack();
  await pass(5);
  assert.equal(stateOf().isPlaying, false);

  await player.toggle();
  assert.ok(el.src.includes('hush2'));
  assert.equal(stateOf().isPlaying, true);
});

test('after three minutes without a connection the player gives up and stays on the song', async (t) => {
  await player.playQueue([{ id: 'far1', title: 'One' }, { id: 'far2', title: 'Two' }, { id: 'far3', title: 'Three' }], 0);
  const el = elementWith('far1');
  const settle = () => new Promise((r) => setImmediate(r));
  let asked = 0;
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: Date.now() });
  await withFetch(
    () => {
      asked++;
      return noNetwork();
    },
    async () => {
      el.finish();
      await settle();
      for (let i = 0; i < 30 && stateOf().isLoading; i++) {
        t.mock.timers.tick(15000);
        await settle();
      }
    },
  );
  t.mock.timers.reset();
  assert.equal(stateOf().isLoading, false);
  assert.ok(stateOf().error);
  assert.equal(stateOf().index, 1);
  assert.ok(asked <= 16, `${asked} requests`);

  await player.toggle();
  assert.ok(el.src.includes('far2'), 'Play tries the song again');
});

test('a song that waited for hours does not start by itself, nor after the sleep timer', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const lose = async (id) => {
    await player.playQueue([{ id: `${id}1`, title: 'One' }, { id: `${id}2`, title: 'Two' }], 0);
    await withFetch(noNetwork, async () => {
      elementWith(`${id}1`).finish();
      await pass(5);
    });
    assert.equal(stateOf().isLoading, true);
    assert.equal(mediaSession.metadata.title, 'Two', 'the lock screen names the song that waits');
  };
  await lose('hours');
  t.mock.timers.tick(4 * 3600000);
  networkIsBack();
  await pass(5);
  assert.equal(stateOf().isPlaying, false);
  assert.equal(stateOf().isLoading, false);

  player.setSleepTimer(0.0005);
  await lose('sleep');
  t.mock.timers.tick(1000);
  await pass(60);
  assert.equal(stateOf().isLoading, false);
  networkIsBack();
  await pass(5);
  assert.equal(stateOf().isPlaying, false);
});

async function crossfading(from, to) {
  settings.set('crossfade', true);
  settings.set('crossfadeSeconds', 4);
  player.setVolume(1);
  await player.playQueue([{ id: from, title: from }, { id: to, title: to }], 0);
  const out = elementWith(from);
  out.duration = 200;
  out.currentTime = 193;
  out.dispatch('timeupdate');
  await pass(5);
  out.currentTime = 197;
  out.dispatch('timeupdate');
  const incoming = elementWith(to);
  assert.equal(incoming.paused, false, 'the fade has started');
  return { out, incoming };
}

test('a pause during a crossfade stops both songs, and Play starts the fade over', async () => {
  const { out, incoming } = await crossfading('fadeA1', 'fadeA2');
  player.pause();
  assert.equal(out.paused, true);
  assert.equal(incoming.paused, true);
  assert.equal(stateOf().index, 0);
  const gain = FakeAudioContext.first.gainNodes[FakeAudio.instances.indexOf(out)].gain;
  assert.equal(gain.value, 1, 'the paused song has its volume back');

  player.toggle();
  out.dispatch('timeupdate');
  await pass(5);
  out.dispatch('timeupdate');
  assert.equal(elementWith('fadeA2').paused, false);
});

test('a seek back during a crossfade leaves only the current song', async () => {
  const { out, incoming } = await crossfading('fadeB1', 'fadeB2');
  player.seek(30);
  assert.equal(incoming.paused, true);
  assert.equal(out.paused, false);
  assert.equal(out.currentTime, 30);
});

test('Previous during a crossfade starts the current song over, alone and at full volume', async () => {
  const { out, incoming } = await crossfading('fadeD1', 'fadeD2');
  await player.prev();
  assert.equal(incoming.paused, true);
  assert.equal(out.currentTime, 0);
  assert.equal(FakeAudioContext.first.gainNodes[FakeAudio.instances.indexOf(out)].gain.value, 1);
});

test('moving to the end of a paused song does not start the next one', async () => {
  const { out, incoming } = await crossfading('fadeE1', 'fadeE2');
  player.pause();
  out.currentTime = 193;
  out.dispatch('timeupdate');
  await pass(5);
  out.currentTime = 198;
  out.dispatch('timeupdate');
  assert.equal(incoming.paused, true);
});

test('the volume set during a crossfade applies to the incoming song', async () => {
  await crossfading('fadeC1', 'fadeC2');
  const calls = FakeAudioContext.first.gainCalls;
  calls.length = 0;
  player.setVolume(0.25);
  assert.deepEqual(calls.filter(([kind]) => kind === 'linearRampToValueAtTime').map(([, value]) => value), [0.25]);
  player.setVolume(1);
});

test('a pause while the next song still buffers does not leave it silent', async () => {
  settings.set('crossfade', false);
  player.setVolume(1);
  await player.playQueue([{ id: 'slow1', title: 'One' }, { id: 'slow2', title: 'Two' }], 0);
  const el = elementWith('slow1');
  el.duration = 200;
  el.currentTime = 195;
  el.dispatch('timeupdate');
  await pass(5);
  const next = elementWith('slow2');
  let interrupt;
  const play = next.play;
  next.play = function () {
    play.call(this);
    return new Promise((_, reject) => (interrupt = reject));
  };
  el.finish();
  next.play = play;
  assert.equal(stateOf().index, 1);

  player.toggle();
  interrupt(new DOMException('interrupted by pause()', 'AbortError'));
  await pass();
  player.toggle();
  assert.equal(next.paused, false);
  const gain = FakeAudioContext.first.gainNodes[FakeAudio.instances.indexOf(next)].gain;
  assert.equal(gain.value, 1);
});

test('a late link of a removed song is not played under the title of the next one', async () => {
  settings.set('crossfade', false);
  let release;
  held.set('lateX', new Promise((r) => (release = r)));
  try {
    await player.playQueue([{ id: 'lateA', title: 'A' }, { id: 'lateX', title: 'X' }, { id: 'lateY', title: 'Y' }], 0);
    const el = elementWith('lateA');
    el.duration = 200;
    el.currentTime = 192;
    el.dispatch('timeupdate');
    await pass();
    await player.removeFromQueue(1);
    el.dispatch('timeupdate');
    await pass(5);
    assert.ok(elementWith('lateY'), 'the new next song is prepared');
    release();
    await pass(5);
    assert.equal(elementWith('lateX'), undefined);
    el.finish();
    assert.equal(stateOf().queue[stateOf().index].title, 'Y');
    assert.equal(elementWith('lateY').paused, false);
  } finally {
    held.delete('lateX');
  }
});

async function nearTheEnd(id, next) {
  settings.set('crossfade', false);
  await player.playQueue([{ id, title: id }, next], 0);
  const el = elementWith(id);
  el.duration = 200;
  let time = 191;
  return {
    el,
    ticks: async (n) => {
      for (let i = 0; i < n; i++) {
        el.currentTime = time += 0.25;
        el.dispatch('timeupdate');
        await new Promise((r) => setImmediate(r));
      }
    },
  };
}
const requestsFor = (id) => streamedUrls.filter((url) => url.includes(id)).length;

test('a next song that cannot be prepared is asked for a few times, not on every tick', async (t) => {
  failingLinks.add('busy2');
  notFoundLinks.add('gone2');
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  try {
    const busy = await nearTheEnd('busy1', missing('busy2'));
    await busy.ticks(4);
    assert.equal(requestsFor('busy2'), 1);
    for (let i = 0; i < 6; i++) {
      t.mock.timers.tick(3000);
      await busy.ticks(2);
    }
    assert.equal(requestsFor('busy2'), 3);

    const gone = await nearTheEnd('gone1', missing('gone2'));
    await gone.ticks(4);
    t.mock.timers.tick(3000);
    await gone.ticks(4);
    assert.equal(requestsFor('gone2'), 1, 'a song that is not on YouTube is not asked for twice');
  } finally {
    failingLinks.delete('busy2');
    notFoundLinks.delete('gone2');
  }
});

test('a prepared song whose audio breaks is prepared again before the current one ends', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const { el, ticks } = await nearTheEnd('fix1', missing('fix2'));
  await ticks(1);
  const next = elementWith('fix2');
  next.dispatch('error');
  await ticks(2);
  assert.equal(requestsFor('fix2'), 1);
  t.mock.timers.tick(3000);
  await ticks(1);
  assert.equal(requestsFor('fix2'), 2);

  next.dispatch('error');
  el.finish();
  await new Promise((r) => setImmediate(r));
  assert.equal(stateOf().index, 1);
  assert.equal(requestsFor('fix2'), 3, 'a broken song is not started, its link is asked for anew');
  assert.ok(el.src.includes('fix2'));
});

test('a song added while the last one fades into the first one plays next', async () => {
  settings.set('crossfade', true);
  settings.set('crossfadeSeconds', 4);
  player.cycleRepeat();
  assert.equal(stateOf().repeat, 'all');
  try {
    await player.playQueue([{ id: 'wrap1', title: 'One' }, { id: 'wrap2', title: 'Two' }], 1);
    const out = elementWith('wrap2');
    out.duration = 200;
    for (const time of [193, 197]) {
      out.currentTime = time;
      out.dispatch('timeupdate');
      await pass(5);
    }
    assert.equal(elementWith('wrap1').paused, false, 'the fade has started');
    await player.addToQueue({ id: 'wrap3', title: 'Three' });
    out.dispatch('timeupdate');
    await pass(5);
    out.dispatch('timeupdate');
    out.finish();
    assert.equal(stateOf().index, 2);
    assert.equal(elementWith('wrap3').paused, false);
  } finally {
    player.cycleRepeat();
    player.cycleRepeat();
  }
});

test('a song picked while autoplay looks for more is not replaced', async () => {
  settings.set('crossfade', false);
  settings.set('autoplay', true);
  let found;
  player.setHooks({ autoplay: () => new Promise((r) => (found = r)) });
  try {
    for (const leave of [(el) => el.finish(), () => player.next()]) {
      await player.playQueue([{ id: 'auto1', title: 'One' }, { id: 'auto2', title: 'Two' }], 1);
      leave(elementWith('auto2'));
      await pass();
      await player.jumpTo(0);
      found([{ id: 'auto3', title: 'Three' }]);
      await pass(5);
      assert.equal(stateOf().index, 0);
      assert.equal(stateOf().queue.length, 3);
    }
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('Pause works while autoplay looks for more', async () => {
  settings.set('crossfade', false);
  settings.set('autoplay', true);
  let found;
  player.setHooks({ autoplay: () => new Promise((r) => (found = r)) });
  try {
    for (const [leave, pause] of [
      [() => player.next(), () => player.pause()],
      [(el) => el.finish(), () => player.toggle({ cancel: true })],
    ]) {
      await player.playQueue([{ id: 'wait1', title: 'Last' }]);
      const el = elementWith('wait1');
      leave(el);
      await pass();
      const plays = el.playCalls;
      pause();
      assert.equal(stateOf().isPlaying, false);
      found([{ id: 'wait2', title: 'Similar' }]);
      await pass(5);
      const s = stateOf();
      assert.deepEqual([s.isPlaying, s.index, s.queue.length, el.playCalls], [false, 0, 2, plays]);
      await player.next();
      assert.deepEqual([stateOf().isPlaying, stateOf().index], [true, 1]);
    }
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('Next pressed twice, or as the song ends, plays the first song autoplay finds', async () => {
  settings.set('crossfade', false);
  settings.set('autoplay', true);
  let found;
  player.setHooks({ autoplay: () => new Promise((r) => (found = r)) });
  try {
    for (const first of [() => player.next(), (el) => el.finish()]) {
      await player.playQueue([{ id: 'twice1', title: 'Last' }]);
      first(elementWith('twice1'));
      await pass();
      player.next();
      await pass();
      found([{ id: 'twice2', title: 'A' }, { id: 'twice3', title: 'B' }]);
      await pass(5);
      assert.deepEqual([stateOf().index, stateOf().queue.length], [1, 3]);
    }
    await player.playQueue([{ id: 'twice4', title: 'Last' }]);
    player.next();
    await pass();
    elementWith('twice4').finish();
    found([]);
    await pass(5);
    assert.deepEqual([stateOf().index, stateOf().isPlaying], [0, false], 'nothing found: the music stops');
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('autoplay asks again at the end of the song and on Next after a lost request', async () => {
  settings.set('crossfade', false);
  settings.set('autoplay', true);
  let calls = 0;
  let failing = 0;
  player.setHooks({
    autoplay: async () => {
      if (++calls <= failing) throw new Error('Failed to fetch');
      return [{ id: 'later', title: 'Similar' }];
    },
  });
  const lastSeconds = async (failures) => {
    calls = 0;
    failing = failures;
    await player.playQueue([{ id: 'lone', title: 'Last' }]);
    const el = elementWith('lone');
    el.duration = 200;
    for (el.currentTime = 192; el.currentTime < 195; el.currentTime++) {
      el.dispatch('timeupdate');
      await pass();
    }
    assert.equal(calls, 1, 'not on every tick');
    el.finish();
    await pass(5);
  };
  try {
    await lastSeconds(1);
    assert.deepEqual([calls, stateOf().index, stateOf().isPlaying], [2, 1, true]);
    await lastSeconds(2);
    assert.deepEqual([calls, stateOf().index, stateOf().isPlaying], [2, 0, false]);
    await player.next();
    assert.deepEqual([calls, stateOf().index, stateOf().isPlaying], [3, 1, true]);
  } finally {
    settings.set('autoplay', false);
    player.setHooks({ autoplay: null });
  }
});

test('adding an album to the queue saves the queue once', async () => {
  const { queueRows } = await import('../src/lib/library.js');
  settings.set('crossfade', false);
  await player.playQueue([{ id: 'bulk0', title: 'Zero' }], 0);
  const { setItem } = localStorage;
  let writes = 0;
  localStorage.setItem = (key, value) => {
    if (key === 'kaikku_queue') writes++;
    setItem(key, value);
  };
  try {
    queueRows(Array.from({ length: 300 }, (_, i) => ({ deezerId: `bulk${i + 1}`, title: `Song ${i + 1}`, artists: [] })));
  } finally {
    localStorage.setItem = setItem;
  }
  assert.equal(writes, 1);
  assert.equal(stateOf().queue.length, 301);
  assert.equal(stateOf().queue[300].title, 'Song 300');
});

test('Play on a whole list moves past a song that cannot be played', async () => {
  const { playRows } = await import('../src/lib/library.js');
  settings.set('crossfade', false);
  failingLinks.add('whole1');
  try {
    await playRows([{ deezerId: 'whole1', title: 'One' }, { deezerId: 'whole2', title: 'Two' }], null, { kind: 'album', id: '5' });
    await pass(10);
    assert.equal(stateOf().index, 1);
    assert.equal(stateOf().isPlaying, true);
  } finally {
    failingLinks.delete('whole1');
  }
});

test('radio starts with one request before the link of its first song', async () => {
  const { playArtistRadio } = await import('../src/lib/library.js');
  radioTracks.direct = [{ id: 'dir1', title: 'One', artist: 'A', artist_id: '7' }, { id: 'dir2', title: 'Two', artist: 'A', artist_id: '7' }];
  const asked = [];
  const real = global.fetch;
  await withFetch(
    (url) => {
      asked.push(url);
      return real(url);
    },
    () => playArtistRadio('direct'),
  );
  assert.deepEqual(asked.slice(0, 2), ['/api/discover/artists/direct/radio', `/api/stream/deezer/${stateOf().queue[stateOf().index].deezerId}/url`]);
});
