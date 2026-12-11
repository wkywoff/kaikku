export function createDockTap(getDock) {
  let tapTarget = null;
  return {
    down(e, dockHidden) {
      const dock = getDock();
      const underDock = dockHidden && e?.type === 'pointerdown' && !!dock && e.clientY >= dock.getBoundingClientRect().top;
      tapTarget = underDock ? e.target : null;
    },
    click(e) {
      const target = tapTarget;
      tapTarget = null;
      const dock = getDock();
      if (!target || !dock?.contains(e.target)) return;
      e.stopPropagation();
      e.preventDefault();
      if (target.isConnected && !dock.contains(target)) target.click?.();
    },
  };
}
