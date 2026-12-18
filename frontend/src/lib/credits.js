const ROLE_KEYS = {
  'Main Artist': 'mainArtist',
  'Featured Artist': 'featuredArtist',
  Composer: 'composer',
  Lyricist: 'lyricist',
  Writer: 'writer',
  Author: 'writer',
  Songwriter: 'writer',
  Producer: 'producer',
  'Studio Producer': 'producer',
  'Co-Producer': 'coProducer',
  'Executive Producer': 'executiveProducer',
  Arranger: 'arranger',
  'Recording Arranger': 'arranger',
  Vocalist: 'vocals',
  Vocals: 'vocals',
  'Background Vocals': 'backgroundVocals',
  'Mixing Engineer': 'mixing',
  'Mastering Engineer': 'mastering',
  'Recording Engineer': 'recording',
  Engineer: 'engineer',
  Programmer: 'programming',
  'Synthesizer Programming': 'programming',
};

const GROUP_KEYS = {
  Artist: 'artists',
  'Composition & Lyrics': 'writing',
  'Production & Engineering': 'production',
  Performers: 'performers',
};

export const roleKey = (role) => (ROLE_KEYS[role] ? `credits.role.${ROLE_KEYS[role]}` : null);
export const groupKey = (group) => (GROUP_KEYS[group] ? `credits.group.${GROUP_KEYS[group]}` : null);

export function groupCredits(people) {
  const groups = [];
  for (const p of people || []) {
    const name = p.group || '';
    let g = groups.find((x) => x.name === name);
    if (!g) groups.push((g = { name, people: [] }));
    let person = g.people.find((x) => x.name === p.name);
    if (!person) g.people.push((person = { name: p.name, artistId: p.artist_id || null, roles: [] }));
    if (p.role && !person.roles.includes(p.role)) person.roles.push(p.role);
    if (!person.artistId && p.artist_id) person.artistId = p.artist_id;
  }
  return groups;
}
