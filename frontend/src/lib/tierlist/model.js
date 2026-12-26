import { normalizeText } from '../rows.js';

export const SYSTEMS = ['letters', 'numbers', 'scores'];
export const SCORES = [10, 9, 8, 7, 6, 5, 4, 3, 2, 1];
export const TIER_COLORS = ['#ff7f7f', '#ffbf7f', '#ffdf7f', '#ffff7f', '#bfff7f', '#7fff7f', '#7fffff', '#7fbfff', '#7f7fff', '#ff7fff', '#bf7fbf', '#c4c4c4'];

const PRESETS = {
  letters: [
    ['S', 0],
    ['A', 1],
    ['B', 2],
    ['C', 3],
    ['D', 4],
    ['F', 11],
  ],
  numbers: [
    ['5', 5],
    ['4', 4],
    ['3', 2],
    ['2', 1],
    ['1', 0],
  ],
  scores: [],
};

const DRAFT_KEY = 'kaikku_tierlist';
const DRAFT_VERSION = 1;

let tierSeq = 0;
const tierId = () => `t${Date.now().toString(36)}${(tierSeq++).toString(36)}`;

export function defaultTiers(system) {
  return (PRESETS[system] || []).map(([label, color]) => ({ id: tierId(), label, color: TIER_COLORS[color], items: [] }));
}

export function newDraft({ source, title, system, items }) {
  return { v: DRAFT_VERSION, source, title, system, items, tiers: defaultTiers(system), scores: {} };
}

const withoutItem = (tiers, itemId) => tiers.map((tier) => (tier.items.includes(itemId) ? { ...tier, items: tier.items.filter((id) => id !== itemId) } : tier));

export function place(draft, itemId, tierId, beforeId = null) {
  const tiers = withoutItem(draft.tiers, itemId).map((tier) => {
    if (tier.id !== tierId) return tier;
    const at = beforeId ? tier.items.indexOf(beforeId) : -1;
    const items = [...tier.items];
    items.splice(at < 0 ? items.length : at, 0, itemId);
    return { ...tier, items };
  });
  return { ...draft, tiers };
}

export function unplace(draft, itemId) {
  return { ...draft, tiers: withoutItem(draft.tiers, itemId) };
}

export function tierOf(draft, itemId) {
  return draft.tiers.find((tier) => tier.items.includes(itemId)) || null;
}

export function unplaced(draft) {
  const placed = new Set(draft.tiers.flatMap((tier) => tier.items));
  return draft.items.filter((item) => !placed.has(item.id));
}

export function updateTier(draft, id, patch) {
  return { ...draft, tiers: draft.tiers.map((tier) => (tier.id === id ? { ...tier, ...patch } : tier)) };
}

export function addTier(draft, nextTo, below) {
  const at = draft.tiers.findIndex((tier) => tier.id === nextTo);
  const tiers = [...draft.tiers];
  const used = new Set(tiers.map((tier) => tier.color));
  const color = TIER_COLORS.find((c) => !used.has(c)) || TIER_COLORS[TIER_COLORS.length - 1];
  tiers.splice(at < 0 ? tiers.length : at + (below ? 1 : 0), 0, { id: tierId(), label: '?', color, items: [] });
  return { ...draft, tiers };
}

export function removeTier(draft, id) {
  return { ...draft, tiers: draft.tiers.filter((tier) => tier.id !== id) };
}

export function moveTier(draft, id, step) {
  const from = draft.tiers.findIndex((tier) => tier.id === id);
  const to = from + step;
  if (from < 0 || to < 0 || to >= draft.tiers.length) return draft;
  const tiers = [...draft.tiers];
  [tiers[from], tiers[to]] = [tiers[to], tiers[from]];
  return { ...draft, tiers };
}

export function setScore(draft, itemId, score) {
  const scores = { ...draft.scores };
  if (SCORES.includes(score)) scores[itemId] = score;
  else delete scores[itemId];
  return { ...draft, scores };
}

export function ranked(draft) {
  return draft.items
    .map((item, i) => ({ item, i, score: draft.scores[item.id] }))
    .filter((x) => x.score)
    .sort((a, b) => b.score - a.score || a.i - b.i)
    .map(({ item, score }) => ({ ...item, score }));
}

export function ratedCount(draft) {
  if (draft.system === 'scores') return draft.items.filter((item) => draft.scores[item.id]).length;
  return draft.items.length - unplaced(draft).length;
}

export function sharesOneCover(items) {
  return items.length > 1 && new Set(items.map((item) => item.coverUrl || '')).size === 1;
}

export function releaseYears(albums) {
  return [...new Set(albums.map((a) => yearOf(a.release_date)).filter(Boolean))].sort((a, b) => b - a);
}

export const yearOf = (date) => {
  const y = parseInt(String(date || '').slice(0, 4), 10);
  return y > 0 ? y : null;
};

export function filterReleases(albums, { year = null, types = null } = {}, category = (t) => t) {
  return albums
    .filter((a) => !year || yearOf(a.release_date) === year)
    .filter((a) => !types || types.includes(category(a.record_type)))
    .sort((a, b) => (a.release_date || '').localeCompare(b.release_date || ''));
}

const FEATURING = /\s*[([](?:feat|ft|with)\.?\s[^)\]]*[)\]]/gi;
const SAME_SONG_MS = 5000;

export function trackKey(title) {
  return normalizeText(String(title || '').replace(FEATURING, '')).replace(/\s+/g, ' ');
}

export const artistAndTitle = (track) => `${track.artists?.[0]?.id || track.artist}|${trackKey(track.title)}`;

export function dedupeTracks(tracks, keyOf = (track) => trackKey(track.title)) {
  const isrcs = new Set();
  const lengths = new Map();
  const out = [];
  for (const track of tracks) {
    const key = keyOf(track);
    const seen = lengths.get(key) || [];
    const sameTitle = seen.some((ms) => !ms || !track.durationMs || Math.abs(ms - track.durationMs) <= SAME_SONG_MS);
    const repeat = (track.isrc && isrcs.has(track.isrc)) || sameTitle;
    if (track.isrc) isrcs.add(track.isrc);
    if (repeat) continue;
    lengths.set(key, [...seen, track.durationMs || 0]);
    out.push(track);
  }
  return out;
}

const storage = () => (typeof localStorage === 'undefined' ? null : localStorage);

export function loadDraft(store = storage()) {
  try {
    const draft = JSON.parse(store?.getItem(DRAFT_KEY) || 'null');
    if (draft?.v !== DRAFT_VERSION || !Array.isArray(draft.items) || !Array.isArray(draft.tiers) || !SYSTEMS.includes(draft.system)) return null;
    return { ...draft, scores: draft.scores || {} };
  } catch {
    return null;
  }
}

export function saveDraft(draft, store = storage()) {
  try {
    store?.setItem(DRAFT_KEY, JSON.stringify(draft));
    return true;
  } catch {
    return false;
  }
}

export function clearDraft(store = storage()) {
  try {
    store?.removeItem(DRAFT_KEY);
  } catch {
    return;
  }
}
