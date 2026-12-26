const THUMB_WIDTH = 12;

export function ratioAt(x, width) {
  const travel = width - THUMB_WIDTH;
  if (!(travel > 0)) return 0;
  return Math.min(1, Math.max(0, (x - THUMB_WIDTH / 2) / travel));
}
