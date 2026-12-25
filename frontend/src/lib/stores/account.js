import { api } from '../api.js';
import { createLoader } from '../loader.js';
import { refreshOnReturn } from '../refreshOnReturn.js';
import { loadCollection } from './collection.js';
import { me } from './me.js';

const profile = createLoader(api.me, (found) => me.set(found));

export function loadAccount() {
  refreshOnReturn(loadCollection);
  return Promise.all([profile.load(), loadCollection()]);
}
