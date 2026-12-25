import { get } from 'svelte/store';
import { navStore, navigate, paths } from './stores/nav.js';

const PAUSE_MS = 250;

export function createTypedSearch() {
  let timer = null;
  const stop = () => clearTimeout(timer);
  const onSearch = () => get(navStore).view === 'search';
  const open = (query) => navigate(paths.search(query), { replace: onSearch() });
  const leave = navStore.subscribe(({ view }) => view !== 'search' && stop());
  return {
    typed(query) {
      stop();
      timer = setTimeout(() => open(query().trim()), PAUSE_MS);
    },
    clear() {
      stop();
      open('');
    },
    destroy() {
      stop();
      leave();
    },
  };
}
