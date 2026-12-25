import { OUTAGE_PATIENCE_MS, retryDelay } from './stores/player/outage.js';

const TIMEOUT_MS = 15000;

const mayPass = (e) => !e.status || (e.status >= 502 && e.status <= 504);
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export async function resend(send) {
  let waited = 0;
  for (let tries = 0; ; tries++) {
    try {
      return await send({ signal: AbortSignal.timeout?.(TIMEOUT_MS) });
    } catch (e) {
      const wait = retryDelay(tries);
      waited += wait;
      if (!mayPass(e) || waited > OUTAGE_PATIENCE_MS) throw e;
      await pause(wait);
    }
  }
}
