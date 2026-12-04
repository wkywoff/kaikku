const russianYearMark = /\s*г\.$/;

export function countryName(code, lang) {
  try {
    return new Intl.DisplayNames([lang], { type: 'region' }).of(code) || code;
  } catch {
    return code;
  }
}

export function lifeDate(date, lang) {
  const [y, m, d] = date.split('-').map(Number);
  if (!m) return String(y);
  const options = d
    ? { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }
    : { month: 'long', year: 'numeric', timeZone: 'UTC' };
  return new Intl.DateTimeFormat(lang, options).format(new Date(Date.UTC(y, m - 1, d || 1))).replace(russianYearMark, '');
}

function placeLabel(facts, lang) {
  const country = facts.country ? countryName(facts.country, lang) : '';
  if (facts.place && country && facts.place !== country) return `${facts.place}, ${country}`;
  return facts.place || country;
}

function lifeLabel(facts, lang, t) {
  const { began, ended } = facts;
  if (facts.kind === 'person') {
    const parts = [];
    if (began) parts.push(t('artist.born', { date: lifeDate(began, lang) }));
    if (ended) parts.push(t('artist.died', { date: lifeDate(ended, lang) }));
    return parts;
  }
  const from = began.slice(0, 4);
  const to = ended.slice(0, 4);
  if (from && to) return [from === to ? from : `${from}–${to}`];
  if (from) return [t('artist.since', { year: from })];
  if (to) return [t('artist.until', { year: to })];
  return [];
}

export function factLabels(facts, lang, t) {
  if (!facts) return [];
  const place = placeLabel(facts, lang);
  const life = lifeLabel({ began: '', ended: '', ...facts }, lang, t);
  return [...(place ? [{ icon: 'place', text: place }] : []), ...life.map((text) => ({ icon: 'date', text }))];
}
