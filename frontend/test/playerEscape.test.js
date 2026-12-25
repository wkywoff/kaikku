import { test } from 'node:test';
import assert from 'node:assert/strict';

const listeners = { keydown: new Set(), fullscreenchange: new Set() };
const listening = {
  addEventListener: (type, fn) => listeners[type]?.add(fn),
  removeEventListener: (type, fn) => listeners[type]?.delete(fn),
};
global.window = { ...listening };
global.location = { pathname: '/', search: '' };
global.history = { state: null, pushState() {}, replaceState() {}, go() {} };
global.matchMedia = () => ({ matches: false });
global.document = { ...listening, fullscreenElement: null, activeElement: null, body: { classList: { add() {}, remove() {} } } };
global.HTMLElement = class {};

const { modal } = await import('../src/lib/modal.js');
const { contextMenu } = await import('../src/lib/stores/contextMenu.js');
const { escapeCloses } = await import('../src/lib/playerEscape.js');

const windowNode = () => ({ hasAttribute: () => true, addEventListener() {}, removeEventListener() {}, contains: () => true, focus() {} });
const openCredits = () => modal(windowNode(), { lift: false });

function openPlayer(options) {
  let closed = 0;
  const leave = escapeCloses(() => closed++, options);
  const during = (act) => {
    const before = closed;
    act();
    return closed - before;
  };
  return {
    leave,
    press: (key = 'Escape') => during(() => listeners.keydown.forEach((fn) => fn({ key }))),
    browserLeavesFullScreen: () =>
      during(() => {
        document.fullscreenElement = null;
        listeners.fullscreenchange.forEach((fn) => fn());
      }),
  };
}

test('Escape belongs to what is on top of the full player', () => {
  const player = openPlayer();
  const credits = openCredits();
  assert.equal(player.press(), 0, 'the credits window');
  credits.destroy();
  assert.equal(player.press(), 1, 'nothing on top');

  contextMenu.set({ items: [] });
  assert.equal(player.press(), 0, 'the song menu');
  contextMenu.set(null);

  const cover = modal(windowNode(), { keepPlayer: true });
  assert.equal(player.press(), 1, 'a big cover on the page behind the player');
  cover.destroy();
  assert.equal(player.press('a'), 0);
  assert.equal(player.browserLeavesFullScreen(), 0, 'it was not opened in full screen');
  player.leave();
  assert.equal(player.press(), 0, 'the player is gone');
});

test('in full screen, where the browser takes Escape for itself, the player stays under the credits window', () => {
  const player = openPlayer({ fullscreen: true });
  document.fullscreenElement = {};
  assert.equal(player.press(), 0, 'the browser leaves full screen first');
  const credits = openCredits();
  assert.equal(player.browserLeavesFullScreen(), 0);
  assert.equal(player.press(), 0, 'the credits window is next');
  credits.destroy();
  assert.equal(player.press(), 1, 'then the player');

  document.fullscreenElement = {};
  assert.equal(player.browserLeavesFullScreen(), 1, 'nothing on top');
  player.leave();
  assert.equal(player.browserLeavesFullScreen(), 0, 'the player is gone');
});
