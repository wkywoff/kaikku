import { partsOf } from './partsOf.js';

const SPOTIFY = /(?:open\.spotify\.com\/|spotify:)(?:intl-[a-z-]+\/)?(?:embed\/)?(playlist|album)[/:][A-Za-z0-9]{22}/i;

export function spotifyLink(text) {
  const t = String(text || '').trim();
  return SPOTIFY.test(t) && !t.includes('\n') ? t : null;
}

export function parseTrackList(text) {
  const csv = parseCsvList(text);
  if (csv) return csv;
  const out = [];
  for (let line of String(text || '').split(/\r?\n/)) {
    line = line.trim().replace(/^\d+\s*[.)]\s*/, '');
    if (!line) continue;
    const m = line.match(/^(.+?)\s+[-–—]\s+(.+)$/);
    out.push(m ? { title: m[2].trim(), artists: splitArtists(m[1]) } : { title: line, artists: [] });
  }
  return out;
}

export function artistParts(matches, size) {
  const byArtist = new Map();
  matches.forEach((m, i) => {
    if (!m) return;
    if (!byArtist.has(m.artist_id)) byArtist.set(m.artist_id, []);
    byArtist.get(m.artist_id).push(i);
  });
  const parts = [];
  for (const songs of byArtist.values()) {
    for (const some of partsOf(songs, size)) {
      const last = parts[parts.length - 1];
      if (last && last.length + some.length <= size) last.push(...some);
      else parts.push(some);
    }
  }
  return parts;
}

function splitArtists(s) {
  return s
    .split(/\s*[,;]\s*/)
    .map((a) => a.trim())
    .filter(Boolean);
}

export function parseCsv(text) {
  const rows = [];
  let row = [];
  let field = '';
  let quoted = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c === '"' && text[i + 1] === '"') {
        field += '"';
        i++;
      } else if (c === '"') quoted = false;
      else field += c;
    } else if (c === '"') quoted = true;
    else if (c === ',') {
      row.push(field);
      field = '';
    } else if (c === '\n' || c === '\r') {
      if (c === '\r' && text[i + 1] === '\n') i++;
      row.push(field);
      rows.push(row);
      row = [];
      field = '';
    } else field += c;
  }
  if (field || row.length) {
    row.push(field);
    rows.push(row);
  }
  return rows.filter((r) => r.some((f) => f.trim()));
}

function parseCsvList(text) {
  const firstLine = String(text || '').split(/\r?\n/, 1)[0].toLowerCase();
  if (!firstLine.includes('track name') || !firstLine.includes('artist name')) return null;
  const [header, ...rows] = parseCsv(text);
  const col = (re) => header.findIndex((h) => re.test(h.toLowerCase()));
  const title = col(/track name/);
  const artist = col(/artist name/);
  const duration = col(/duration/);
  const explicit = col(/^\s*explicit\s*$/);
  const flag = (v) => {
    const s = String(v ?? '').trim().toLowerCase();
    return s === 'true' ? true : s === 'false' ? false : undefined;
  };
  return rows
    .map((r) => ({
      title: (r[title] || '').trim(),
      artists: splitArtists(r[artist] || ''),
      ...(duration >= 0 && Number(r[duration]) > 0 ? { duration_ms: Math.round(Number(r[duration])) } : {}),
      ...(explicit >= 0 && flag(r[explicit]) !== undefined ? { explicit: flag(r[explicit]) } : {}),
    }))
    .filter((t) => t.title);
}
