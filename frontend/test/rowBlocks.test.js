import { test } from 'node:test';
import assert from 'node:assert/strict';
import { BLOCK, blocksToDraw, rowTops, spaceAround } from '../src/lib/rowBlocks.js';

const ROW = 56;
const NOTHING = { first: 0, last: 0 };
const plain = (count) => rowTops(count, () => ROW);
const screenAt = (top) => ({ top, bottom: top + 800 });

function covers(tops, blocks, top, bottom) {
  const { above, below } = spaceAround(tops, blocks);
  return above <= Math.max(0, top) && tops[tops.length - 1] - below >= Math.min(tops[tops.length - 1], bottom);
}

test('of a long list only the blocks around the screen are drawn, and the rest keeps its room', () => {
  const tops = plain(5000);
  for (const top of [-450, 0, 1234, 140000, 279500]) {
    const blocks = blocksToDraw(tops, screenAt(top), NOTHING);
    assert.ok(covers(tops, blocks, top - 500, top + 1300), `the screen and some room around it at ${top}`);
    assert.ok((blocks.last - blocks.first) * BLOCK <= 80, `${blocks.last - blocks.first} blocks at ${top}`);
    const { above, below } = spaceAround(tops, blocks);
    const rows = Math.min(5000, blocks.last * BLOCK) - blocks.first * BLOCK;
    assert.equal(above + rows * ROW + below, 5000 * ROW, 'the scroll bar does not move');
  }
});

test('scrolling back and forth over a border does not draw and drop the same block', () => {
  const tops = plain(5000);
  let blocks = blocksToDraw(tops, screenAt(20000), NOTHING);
  blocks = blocksToDraw(tops, screenAt(20600), blocks);
  for (const top of [20590, 20610, 20400, 20600]) assert.deepEqual(blocksToDraw(tops, screenAt(top), blocks), blocks);
  const far = blocksToDraw(tops, screenAt(100000), blocks);
  assert.ok(far.first > blocks.last, 'what is far away is dropped');
  assert.ok((far.last - far.first) * BLOCK <= 80);
});

test('while a song is dragged, drawn rows stay: the finger may hold one of them', () => {
  const tops = plain(5000);
  const start = blocksToDraw(tops, screenAt(0), NOTHING);
  const later = blocksToDraw(tops, screenAt(9000), start, true);
  assert.equal(later.first, 0);
  assert.ok(covers(tops, later, 0, 9800));
  assert.ok(blocksToDraw(tops, screenAt(9000), later).first > 0, 'they go once the song is dropped');
});

test('a list that got shorter is drawn to its end', () => {
  const before = blocksToDraw(plain(5000), screenAt(200000), NOTHING);
  const tops = plain(300);
  const blocks = blocksToDraw(tops, screenAt(200000), before);
  assert.equal(blocks.last, 300 / BLOCK);
  assert.ok(blocks.first < blocks.last);
  assert.deepEqual(blocksToDraw(plain(3), screenAt(200000), before), { first: 0, last: 1 });
  assert.deepEqual(blocksToDraw(plain(0), screenAt(0), before), NOTHING);
});

test('up to a hundred rows the list is drawn whole', () => {
  assert.deepEqual(blocksToDraw(plain(100), screenAt(0), NOTHING), { first: 0, last: 100 / BLOCK });
  assert.deepEqual(blocksToDraw(plain(98), screenAt(-90000), NOTHING), { first: 0, last: 100 / BLOCK });
  assert.ok(blocksToDraw(plain(101), screenAt(0), NOTHING).last < 100 / BLOCK);
});

test('rows of different heights keep their places', () => {
  const heights = Array.from({ length: 1000 }, (_, i) => (i % 25 === 0 ? 100.5 : i % 2 ? 71.4375 : 56));
  const tops = rowTops(1000, (i) => heights[i]);
  assert.equal(tops[1000], heights.reduce((a, b) => a + b));
  const blocks = blocksToDraw(tops, screenAt(30000), NOTHING);
  assert.equal(spaceAround(tops, blocks).above, heights.slice(0, blocks.first * BLOCK).reduce((a, b) => a + b, 0));
  assert.ok(covers(tops, blocks, 29500, 31300));
});
