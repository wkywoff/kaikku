export function onScreen(node, { look, measure }) {
  const scroller = node.closest('main');
  let frame = 0;
  let resized = false;

  function report() {
    frame = 0;
    if (resized) measure();
    resized = false;
    const screen = scroller.getBoundingClientRect();
    const { top } = node.getBoundingClientRect();
    look?.({ top: screen.top - top, bottom: screen.bottom - top });
  }
  function soon() {
    if (look && scroller) frame ||= requestAnimationFrame(report);
  }
  function remeasure() {
    resized = true;
    soon();
  }

  scroller?.addEventListener('scroll', soon, { passive: true });
  const sizes = new ResizeObserver(remeasure);
  sizes.observe(node);
  if (scroller) sizes.observe(scroller);
  remeasure();

  return {
    update(next) {
      look = next.look;
      remeasure();
    },
    destroy() {
      cancelAnimationFrame(frame);
      scroller?.removeEventListener('scroll', soon);
      sizes.disconnect();
    },
  };
}
