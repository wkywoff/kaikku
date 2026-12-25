export const BLOCK = 5;
export const DRAWN_WHOLE = 100;

const AHEAD = 700;
const SPARE = 700;

export function rowTops(count, heightOf) {
  const tops = [0];
  for (let i = 0; i < count; i++) tops.push(tops[i] + heightOf(i));
  return tops;
}

function rowAt(tops, y) {
  let low = 0;
  let high = tops.length - 1;
  while (low < high) {
    const middle = (low + high + 1) >> 1;
    if (tops[middle] <= y) low = middle;
    else high = middle - 1;
  }
  return low;
}

const blocksIn = (count) => Math.ceil(count / BLOCK);

function blocksBetween(tops, from, to) {
  const last = tops.length - 2;
  return { first: Math.floor(Math.min(last, rowAt(tops, from)) / BLOCK), last: blocksIn(Math.min(last, rowAt(tops, to)) + 1) };
}

const clamp = (n, min, max) => Math.max(min, Math.min(max, n));

export function blocksToDraw(tops, view, drawn, keepDrawn = false) {
  const count = tops.length - 1;
  const all = { first: 0, last: blocksIn(count) };
  if (count <= DRAWN_WHOLE) return all;
  const near = blocksBetween(tops, view.top - AHEAD, view.bottom + AHEAD);
  const allowed = keepDrawn ? all : blocksBetween(tops, view.top - AHEAD - SPARE, view.bottom + AHEAD + SPARE);
  return { first: clamp(drawn.first, allowed.first, near.first), last: clamp(drawn.last, near.last, allowed.last) };
}

export function spaceAround(tops, { first, last }) {
  const count = tops.length - 1;
  return { above: tops[Math.min(count, first * BLOCK)], below: tops[count] - tops[Math.min(count, last * BLOCK)] };
}
