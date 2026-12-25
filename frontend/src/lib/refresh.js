const STALE_MS = 5 * 60000;

const onReturn = new Set();
const afterOutage = new Set();
let refreshedAt = Date.now();

const runAll = (refreshers) => refreshers.forEach((refresh) => refresh());

const registerIn = (refreshers) => (refresh) => {
  refreshers.add(refresh);
  return () => refreshers.delete(refresh);
};

if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible' || Date.now() - refreshedAt < STALE_MS) return;
    refreshedAt = Date.now();
    runAll(onReturn);
  });
}

export const refreshOnReturn = registerIn(onReturn);
export const refreshAfterOutage = registerIn(afterOutage);
export const outageOver = () => runAll(afterOutage);
