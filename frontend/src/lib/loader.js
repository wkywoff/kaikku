import { writable } from 'svelte/store';
import { online } from './stores/network.js';
import { retryDelay } from './stores/player/outage.js';

const TIMEOUT_MS = 15000;

export function createLoader(request, apply, afterOutage = () => {}) {
  const loaded = writable(false);
  const tried = writable(false);
  let turn = 0;
  let tries = 0;
  let retry = null;
  let flight = null;

  function reload() {
    clearTimeout(retry);
    retry = null;
    flight = attempt(++turn);
    return flight;
  }

  async function attempt(mine) {
    let answer = null;
    try {
      answer = await request({ signal: AbortSignal.timeout?.(TIMEOUT_MS) });
    } catch {
    }
    if (mine !== turn) return;
    flight = null;
    if (answer) {
      const outage = tries > 0;
      tries = 0;
      apply(answer);
      loaded.set(true);
      if (outage) afterOutage();
    } else retry = setTimeout(reload, retryDelay(tries++));
    tried.set(true);
  }

  online.subscribe((up) => up && retry && reload());

  return { loaded, tried, reload, load: () => flight || reload() };
}
