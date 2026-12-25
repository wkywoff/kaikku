import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';

const listeners = {};
global.window = { addEventListener: (type, fn) => (listeners[type] ||= []).push(fn) };
Object.defineProperty(global, 'navigator', { value: { onLine: true }, configurable: true });
const fire = (type) => listeners[type].forEach((fn) => fn());

const { createLoader } = await import('../src/lib/loader.js');

const settle = async () => {
  for (let i = 0; i < 10; i++) await null;
};

function fakeServer() {
  const calls = [];
  const request = ({ signal } = {}) => new Promise((resolve, reject) => calls.push({ resolve, reject, signal }));
  return { calls, request };
}

test('the pauses between tries grow, and a returned connection ends the pause', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { calls, request } = fakeServer();
    const applied = [];
    const loader = createLoader(request, (answer) => applied.push(answer));
    loader.load();
    for (const wait of [1000, 2000, 4000]) {
      const before = calls.length;
      calls.at(-1).reject(new TypeError('Failed to fetch'));
      await settle();
      mock.timers.tick(wait - 1);
      assert.equal(calls.length, before);
      mock.timers.tick(1);
      assert.equal(calls.length, before + 1);
    }
    calls.at(-1).reject(new Error('HTTP 502'));
    await settle();
    fire('offline');
    fire('online');
    assert.equal(calls.length, 5);
    calls.at(-1).resolve('data');
    await settle();
    assert.deepEqual(applied, ['data']);
    assert.equal(get(loader.loaded), true);
    fire('offline');
    fire('online');
    assert.equal(calls.length, 5, 'nothing left to ask for');
  } finally {
    mock.timers.reset();
  }
});

test('two pages asking at once share a request, a change on the server needs a new one', async () => {
  const { calls, request } = fakeServer();
  const applied = [];
  const loader = createLoader(request, (answer) => applied.push(answer));
  loader.load();
  loader.load();
  assert.equal(calls.length, 1);
  loader.reload();
  assert.equal(calls.length, 2);
  calls[1].resolve('after the change');
  await settle();
  calls[0].resolve('before the change');
  await settle();
  assert.deepEqual(applied, ['after the change'], 'the late answer is dropped');
});

test('a request that hangs is given up after 15 seconds and sent again', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  const { timeout } = AbortSignal;
  AbortSignal.timeout = (ms) => {
    const controller = new AbortController();
    setTimeout(() => controller.abort(), ms);
    return controller.signal;
  };
  try {
    let sent = 0;
    const request = ({ signal }) => new Promise((_, reject) => (sent++, signal.addEventListener('abort', () => reject(signal.reason))));
    createLoader(request, () => {}).load();
    mock.timers.tick(14999);
    await settle();
    assert.equal(sent, 1);
    mock.timers.tick(1);
    await settle();
    mock.timers.tick(1000);
    assert.equal(sent, 2);
  } finally {
    AbortSignal.timeout = timeout;
    mock.timers.reset();
  }
});
