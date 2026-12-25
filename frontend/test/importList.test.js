import { test } from 'node:test';
import assert from 'node:assert/strict';
import { artistParts, parseTrackList, spotifyLink, parseCsv } from '../src/lib/importList.js';

test('lines "Artist — Title" with dashes of any kind, numbering and bare titles', () => {
  const list = parseTrackList(`1. Daft Punk - Get Lucky
2) The Weeknd, Daft Punk – Starboy

Буря — Огни города - Remastered
Just A Title`);
  assert.deepEqual(list, [
    { title: 'Get Lucky', artists: ['Daft Punk'] },
    { title: 'Starboy', artists: ['The Weeknd', 'Daft Punk'] },
    { title: 'Огни города - Remastered', artists: ['Буря'] },
    { title: 'Just A Title', artists: [] },
  ]);
});

test('an Exportify CSV: quoted fields, commas inside quotes, durations, explicit marks', () => {
  const csv = `"Track URI","Track Name","Album Name","Artist Name(s)","Release Date","Duration (ms)","Popularity","Explicit"
"spotify:track:1","Get Lucky (feat. Pharrell Williams, Nile Rodgers)","Random Access Memories","Daft Punk,Pharrell Williams,Nile Rodgers","2013-05-17","369626","80","false"
"spotify:track:2","Say ""Hi""","X","Someone","2020","1000","1","true"
"spotify:track:3","Unknown","X","Someone","2020","1000","1",""
`;
  assert.deepEqual(parseTrackList(csv), [
    { title: 'Get Lucky (feat. Pharrell Williams, Nile Rodgers)', artists: ['Daft Punk', 'Pharrell Williams', 'Nile Rodgers'], duration_ms: 369626, explicit: false },
    { title: 'Say "Hi"', artists: ['Someone'], duration_ms: 1000, explicit: true },
    { title: 'Unknown', artists: ['Someone'], duration_ms: 1000 },
  ]);
  assert.deepEqual(parseCsv('a,"b\nc",d\r\n1,2,3'), [['a', 'b\nc', 'd'], ['1', '2', '3']]);
});

test('Spotify links are recognized, other text is not', () => {
  assert.ok(spotifyLink('https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=abc'));
  assert.ok(spotifyLink('https://open.spotify.com/intl-de/album/4m2880jivSbbyEGAKfITCa'));
  assert.ok(spotifyLink('spotify:playlist:37i9dQZF1DXcBWIGoYBM5M'));
  assert.equal(spotifyLink('Daft Punk - Get Lucky'), null);
  assert.equal(spotifyLink('https://open.spotify.com/track/2Foc5Q5nqNiosCNqttzHof'), null);
});

test('a list of any length is taken whole', () => {
  const lines = Array.from({ length: 900 }, (_, i) => `Artist ${i} - Song ${i}`);
  assert.equal(parseTrackList(lines.join('\n')).length, 900);
  const csv = ['Track Name,Artist Name(s)', ...lines.map((_, i) => `Song ${i},Artist ${i}`)];
  assert.deepEqual(parseTrackList(csv.join('\n'))[899], { title: 'Song 899', artists: ['Artist 899'] });
});

test('matching to albums goes in parts that keep the songs of one artist together', () => {
  const by = (artist) => ({ artist_id: artist });
  const matches = [by('a'), by('b'), null, by('c'), by('a'), by('b'), by('a'), by('d')];
  assert.deepEqual(artistParts(matches, 5), [[0, 4, 6, 1, 5], [3, 7]]);
  assert.deepEqual(artistParts(matches, 2), [[0, 4], [6], [1, 5], [3, 7]]);
  assert.deepEqual(artistParts([null, null], 5), []);
});
