const POLL_MS = 1500;
export const SEARCH_POLLS = 40;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export function searchWatch(ask, show, wait = pause) {
  let latest = 0;
  let closed = false;

  async function follow(link) {
    const my = ++latest;
    const over = () => closed || my !== latest;
    if (link.checked) return;
    for (let i = 0; i < SEARCH_POLLS; i++) {
      await wait(POLL_MS);
      if (over()) return;
      const answer = await ask().catch(() => null);
      if (over()) return;
      if (answer?.checked) {
        show(answer);
        return;
      }
    }
    show({ ...link, failed: true });
  }

  function close() {
    closed = true;
  }

  return { follow, close };
}
