import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { messages } from '../src/lib/i18n.js';

const src = new URL('../src/', import.meta.url);
const SPLIT_BY_HAND = new Set(['artist.likedSongs']);

test('no text is shown with an unfilled {placeholder}', () => {
  const unfilled = [];
  for (const file of readdirSync(src, { recursive: true }).filter((name) => /\.(svelte|js)$/.test(name))) {
    const code = readFileSync(new URL(file, src), 'utf8');
    for (const [, key] of code.matchAll(/\bt\(\s*'([\w.]+)'\s*\)/g)) {
      const texts = [messages.ru[key], messages.en[key]];
      if (!SPLIT_BY_HAND.has(key) && texts.some((text) => /\{\w+\}/.test(text))) unfilled.push(`${file}: ${key}`);
    }
  }
  assert.deepEqual(unfilled, []);
});
