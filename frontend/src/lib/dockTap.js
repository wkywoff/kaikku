const seeksLyrics = (target) => !!target?.closest?.('[data-seek]');

export function createDockTap(getDock) {
  let swallow = false;
  return {
    wakes(e, dockHidden) {
      const tap = e?.type === 'pointerdown';
      if (dockHidden && tap && seeksLyrics(e.target)) {
        swallow = false;
        return false;
      }
      const dock = getDock();
      swallow = dockHidden && tap && !!dock && e.clientY >= dock.getBoundingClientRect().top;
      return true;
    },
    click(e) {
      if (!swallow) return;
      swallow = false;
      if (!getDock()?.contains(e.target)) return;
      e.stopPropagation();
      e.preventDefault();
    },
  };
}
