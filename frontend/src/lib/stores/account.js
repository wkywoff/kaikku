import { api } from '../api.js';
import { createLoader } from '../loader.js';
import { loadCollection } from './collection.js';
import { me } from './me.js';

const profile = createLoader(api.me, (found) => me.set(found));

export const loadAccount = () => Promise.all([profile.load(), loadCollection()]);
