const STALE_MS = 5 * 60000;

const refreshers = new Set();
let refreshedAt = Date.now();

if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible' || Date.now() - refreshedAt < STALE_MS) return;
    refreshedAt = Date.now();
    for (const refresh of refreshers) refresh();
  });
}

export function refreshOnReturn(refresh) {
  refreshers.add(refresh);
  return () => refreshers.delete(refresh);
}
