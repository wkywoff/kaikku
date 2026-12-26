import { test } from 'node:test';
import assert from 'node:assert/strict';
import { httpLink, imageFromTransfer, isTextField, pastedImage, readClipboard, linkErrorKey } from '../src/lib/imageSource.js';

const blob = (type) => ({ type });

function clipboardItem(parts) {
  return {
    types: Object.keys(parts),
    getType: async (type) => {
      const value = parts[type];
      return typeof value === 'string' ? { type, text: async () => value } : value;
    },
  };
}

test('httpLink: only http and https links, trimmed', () => {
  assert.equal(httpLink('  https://example.com/a.png '), 'https://example.com/a.png');
  assert.equal(httpLink('http://example.com'), 'http://example.com/');
  assert.equal(httpLink('ftp://example.com/a.png'), null);
  assert.equal(httpLink('javascript:alert(1)'), null);
  assert.equal(httpLink('data:image/png;base64,AAAA'), null);
  assert.equal(httpLink('example.com/a.png'), null);
  assert.equal(httpLink('see https://example.com/a.png'), null);
  assert.equal(httpLink(''), null);
  assert.equal(httpLink(undefined), null);
});

test('imageFromTransfer: picks the first image file, ignores text and other files', () => {
  const png = blob('image/png');
  assert.equal(
    imageFromTransfer({
      items: [
        { kind: 'string', type: 'text/plain', getAsFile: () => null },
        { kind: 'file', type: 'application/pdf', getAsFile: () => blob('application/pdf') },
        { kind: 'file', type: 'image/png', getAsFile: () => png },
      ],
    }),
    png,
  );
  const jpeg = blob('image/jpeg');
  assert.equal(imageFromTransfer({ items: [], files: [blob('text/plain'), jpeg] }), jpeg);
  assert.equal(imageFromTransfer({ items: [{ kind: 'string', type: 'text/plain' }], files: [] }), null);
  assert.equal(imageFromTransfer(null), null);
});

test('pastedImage: a text field gets the text of a cell copied with its picture', () => {
  const png = blob('image/png');
  const pasted = (text, image) => ({ getData: () => text, items: image ? [{ kind: 'file', type: image.type, getAsFile: () => image }] : [] });
  assert.deepEqual(pastedImage(pasted('Song title', png), true), {});
  assert.deepEqual(pastedImage(pasted('Song title', png), false), { image: png });
  assert.deepEqual(pastedImage(pasted('', png), true), { image: png });
  assert.deepEqual(pastedImage(pasted('https://example.com/a.png'), true), {});
  assert.deepEqual(pastedImage(pasted('https://example.com/a.png'), false), { link: 'https://example.com/a.png' });
  assert.deepEqual(pastedImage(pasted('just text'), false), { link: null });
  const file = { type: 'image/jpeg', name: 'cover.jpg' };
  assert.deepEqual(pastedImage(pasted('cover.jpg', file), true), { image: file }, 'a file copied in a file manager comes with its name');
  assert.deepEqual(pastedImage(pasted('/home/me/cover.jpg', file), true), { image: file });
  assert.deepEqual(pastedImage(pasted('Song title', { type: 'image/png', name: 'image.png' }), true), {});
  assert.deepEqual(pastedImage(null, true), {});
});

test('isTextField: text inputs and textareas, not buttons or checkboxes', () => {
  assert.equal(isTextField({ tagName: 'INPUT', type: 'text' }), true);
  assert.equal(isTextField({ tagName: 'INPUT', type: 'url' }), true);
  assert.equal(isTextField({ tagName: 'INPUT', type: 'checkbox' }), false);
  assert.equal(isTextField({ tagName: 'INPUT', type: 'text', readOnly: true }), false);
  assert.equal(isTextField({ tagName: 'TEXTAREA' }), true);
  assert.equal(isTextField({ tagName: 'DIV', isContentEditable: true }), true);
  assert.equal(isTextField({ tagName: 'BUTTON' }), false);
  assert.equal(isTextField(null), false);
});

test('readClipboard: an image wins over text', async () => {
  const png = blob('image/png');
  const got = await readClipboard({ read: async () => [clipboardItem({ 'text/plain': 'https://example.com/x', 'image/png': png })] });
  assert.deepEqual(got, { image: png });
});

test('readClipboard: a copied image link is returned as a link', async () => {
  assert.deepEqual(await readClipboard({ read: async () => [clipboardItem({ 'text/plain': ' https://example.com/a.jpg ' })] }), { link: 'https://example.com/a.jpg' });
  assert.deepEqual(await readClipboard({ readText: async () => 'https://example.com/b.jpg' }), { link: 'https://example.com/b.jpg' });
});

test('readClipboard: plain text or nothing is empty', async () => {
  assert.deepEqual(await readClipboard({ read: async () => [clipboardItem({ 'text/plain': 'hello' })] }), { empty: true });
  assert.deepEqual(await readClipboard({ read: async () => [] }), { empty: true });
});

test('readClipboard: no API or a refusal is unsupported, never a throw', async () => {
  assert.deepEqual(await readClipboard(undefined), { unsupported: true });
  assert.deepEqual(await readClipboard({}), { unsupported: true });
  const denied = Object.assign(new Error('denied'), { name: 'NotAllowedError' });
  assert.deepEqual(await readClipboard({ read: async () => Promise.reject(denied) }), { unsupported: true });
});

test('linkErrorKey: maps server refusals to messages', () => {
  assert.equal(linkErrorKey({ status: 400 }), 'image.linkRefused');
  assert.equal(linkErrorKey({ status: 413 }), 'image.linkTooBig');
  assert.equal(linkErrorKey({ status: 415 }), 'image.linkNotImage');
  assert.equal(linkErrorKey({ status: 504 }), 'image.linkSlow');
  assert.equal(linkErrorKey({ status: 502 }), 'image.linkFailed');
  assert.equal(linkErrorKey(new TypeError('Failed to fetch')), 'image.linkFailed');
});
