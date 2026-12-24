const DELAYS_MS = [1000, 2000, 4000, 8000, 15000];

export const OUTAGE_PATIENCE_MS = 3 * 60000;

export const unreachable = (e) => !e.status || (e.status >= 502 && e.status <= 504 && !e.data);

export const retryDelay = (tries) => DELAYS_MS[Math.min(tries, DELAYS_MS.length - 1)];
