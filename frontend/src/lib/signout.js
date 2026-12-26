import { auth } from './stores/auth.js';
import { player } from './stores/player.js';
import { recentSearches } from './stores/recentSearches.js';
import { clearDraft } from './tierlist/model.js';

export function clearAccountData() {
  player.clear();
  recentSearches.set([]);
  clearDraft();
}

export function signOut() {
  clearAccountData();
  auth.logout();
}
