import { get } from 'svelte/store';
import { contextMenu } from './stores/contextMenu.js';
import { floatingWindowOpen } from './modal.js';

export function escapeCloses(close, { fullscreen = false } = {}) {
  const onKey = (e) => {
    if (e.key === 'Escape' && !document.fullscreenElement && !get(contextMenu) && !floatingWindowOpen()) close();
  };
  const onFullscreenChange = () => {
    if (fullscreen && !document.fullscreenElement && !floatingWindowOpen()) close();
  };
  window.addEventListener('keydown', onKey, true);
  document.addEventListener('fullscreenchange', onFullscreenChange);
  return () => {
    window.removeEventListener('keydown', onKey, true);
    document.removeEventListener('fullscreenchange', onFullscreenChange);
  };
}
