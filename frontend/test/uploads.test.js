import { test } from 'node:test';
import assert from 'node:assert/strict';
import { recordTypeFor, missingForPublish, naturalCompare, fullDate, prefillFromTags, createQueue, isAudioFile, discsOf, withSeparators, newArtist, isNewArtist, createNewArtists, rowFromCatalog, isLinked, pendingRow, finishRow, withoutTwin, withLast, withFound, canReplaceSong, dateIsChosen, typeIsChosen } from '../src/lib/uploads.js';

const min = 60 * 1000;
const tracks = (n, each = 3 * min) => Array.from({ length: n }, () => ({ durationMs: each }));

test('recordTypeFor: by count and length, like Spotify', () => {
  assert.equal(recordTypeFor([]), 'single');
  assert.equal(recordTypeFor(tracks(1)), 'single');
  assert.equal(recordTypeFor(tracks(3)), 'single');
  assert.equal(recordTypeFor(tracks(4)), 'ep');
  assert.equal(recordTypeFor(tracks(6)), 'ep');
  assert.equal(recordTypeFor(tracks(7)), 'album');
  assert.equal(recordTypeFor(tracks(2, 16 * min)), 'album');
  assert.equal(recordTypeFor(tracks(5, 7 * min)), 'album');
});

test('a type other than the songs call for was chosen by hand, also before the first song', () => {
  assert.equal(typeIsChosen('album', []), true);
  assert.equal(typeIsChosen('single', []), false, 'what a new draft starts with');
  assert.equal(typeIsChosen('ep', [...tracks(2), { sep: true }, ...tracks(2, 0)]), false, 'songs still uploading count');
  assert.equal(typeIsChosen('single', tracks(4)), true);
});

test('missingForPublish names every gap, and files still uploading', () => {
  const full = {
    title: 'Big Miss', artists: [{ id: 'k1' }], recordType: 'single', releaseDate: '2026-10-15',
    rows: [{ id: 'k2', title: 'Song' }],
  };
  assert.deepEqual(missingForPublish(full), []);
  assert.deepEqual(missingForPublish({ ...full, title: ' ', artists: [] }), ['title', 'artists']);
  assert.deepEqual(missingForPublish({ ...full, rows: [] }), ['tracks']);
  assert.deepEqual(missingForPublish({ ...full, rows: [{ id: 'k2', title: '' }, { id: null, title: 'x.flac' }] }), ['track_titles', 'uploading']);
  assert.deepEqual(missingForPublish({ ...full, rows: [{ id: '12345', title: '', other: true }] }), []);
});

test('discsOf numbers tracks by disc, skipping empty discs', () => {
  const sep = { sep: true };
  const rows = [sep, { id: 'a' }, { id: 'b' }, sep, sep, { id: 'c' }, sep];
  assert.deepEqual(
    discsOf(rows).map(({ row, disc, n }) => `${row.id}:${disc}.${n}`),
    ['a:1.1', 'b:1.2', 'c:2.1'],
  );
});

test('withSeparators puts a divider before each next disc', () => {
  let k = 0;
  const rows = withSeparators([{ id: 'a', disc: 1 }, { id: 'b', disc: 2 }, { id: 'c', disc: 2 }, { id: 'd', disc: 3 }], () => `s${++k}`);
  assert.deepEqual(rows.map((r) => r.id || r.key), ['a', 's1', 'b', 'c', 's2', 'd']);
});

test('naturalCompare puts 2 before 10', () => {
  assert.deepEqual(['10 - b.flac', '2 - a.flac', '1 - c.flac'].sort(naturalCompare), ['1 - c.flac', '2 - a.flac', '10 - b.flac']);
});

test('fullDate: only a whole, real date', () => {
  assert.equal(fullDate('2023-05-01'), '2023-05-01');
  assert.equal(fullDate('2023-05-01T10:00:00'), '2023-05-01');
  assert.equal(fullDate('2023'), '');
  assert.equal(fullDate('2023-02-30'), '');
  assert.equal(fullDate(undefined), '');
});

test('prefillFromTags fills only empty, untouched fields', () => {
  const tags = { album: 'Ash', date: '2023-05-01', artist: 'тихийпричал', album_artist: '' };
  assert.deepEqual(prefillFromTags({ title: '', artists: [] }, tags), { title: 'Ash', releaseDate: '2023-05-01', artistQuery: 'тихийпричал' });
  assert.deepEqual(prefillFromTags({ title: 'Mine', artists: [{ id: 'k1' }] }, tags, { releaseDate: true }), {});
  assert.deepEqual(prefillFromTags({ title: '', artists: [] }, { album: 'X' }, { title: true }), {});
  assert.deepEqual(prefillFromTags({ title: '' }, null), {});
});

test('the date in a tag fills in a new draft and never moves a release that has songs or listeners', () => {
  const prefill = (release) => prefillFromTags({ title: 'X', artists: [{ id: 'k1' }] }, { date: '2019-05-01' }, { releaseDate: dateIsChosen(release) });
  assert.deepEqual(prefill({ draft: true, tracks: [] }), { releaseDate: '2019-05-01' });
  assert.deepEqual(prefill({ draft: true, tracks: [{ id: 'k2' }] }), {});
  assert.deepEqual(prefill({ draft: false, tracks: [] }), {});
});

test('isAudioFile: by type or extension', () => {
  assert.ok(isAudioFile({ type: '', name: 'a.FLAC' }));
  assert.ok(isAudioFile({ type: 'audio/mpeg', name: 'a' }));
  assert.ok(!isAudioFile({ type: 'image/png', name: 'cover.png' }));
});

test('createQueue uploads one at a time and retries a busy server', async () => {
  const calls = [];
  let busyOnce = true;
  const done = new Promise((resolve) => {
    const q = createQueue(
      async (item, onProgress) => {
        calls.push(item.file.name);
        onProgress(1);
        if (item.file.name === 'b' && busyOnce) {
          busyOnce = false;
          throw Object.assign(new Error('busy'), { status: 503, retryAfter: 1 });
        }
        if (item.file.name === 'c') throw Object.assign(new Error('not audio'), { status: 400 });
        return { track: { id: `k-${item.file.name}` } };
      },
      () => {
        if (!q.pending && q.items.length === 3) resolve(q);
      },
      { wait: async () => {} },
    );
    q.add([{ name: 'a' }, { name: 'b' }, { name: 'c' }]);
  });
  const q = await done;
  assert.deepEqual(calls, ['a', 'b', 'b', 'c']);
  assert.deepEqual(q.items.map((i) => i.state), ['done', 'done', 'error']);
  assert.equal(q.items[2].error, 'not audio');
  assert.equal(q.items[1].result.track.id, 'k-b');
});

test('a file waiting for the server to be free is not sent once the editor is left', async () => {
  let tries = 0;
  const q = createQueue(
    async () => {
      tries++;
      throw Object.assign(new Error('busy'), { status: 503, retryAfter: 20 });
    },
    () => {},
    { wait: async () => q.stop() },
  );
  q.add([{ name: 'a' }, { name: 'b' }]);
  await new Promise((resolve) => setTimeout(resolve));
  assert.equal(tries, 1);
});

test('createNewArtists creates each new artist once, at save', async () => {
  const names = [];
  const create = async (name) => {
    names.push(name);
    return { id: `k${names.length}`, name };
  };
  const old = { id: '27', name: 'Daft Punk', picture_url: 'x' };
  const lists = [[newArtist('Scapegoat'), old], [newArtist('Scapegoat'), newArtist('Dekma')], null];
  const created = await createNewArtists(() => lists, create);
  assert.deepEqual(names, ['Scapegoat', 'Dekma']);
  const [release, own, asRelease] = lists.map(created);
  assert.deepEqual(release, [{ id: 'k1', name: 'Scapegoat', picture_url: null }, old]);
  assert.deepEqual(own.map((a) => a.id), ['k1', 'k2']);
  assert.equal(asRelease, null);
  assert.ok(isNewArtist(newArtist('x')) && !isNewArtist(old));
});

test('an artist added while another one is being created is created too', async () => {
  let release = [newArtist('First')];
  const created = await createNewArtists(
    () => [release],
    async (name) => {
      if (name === 'First') release = [...release, newArtist('Second')];
      return { id: `k-${name}`, name };
    },
  );
  assert.deepEqual(created(release).map((a) => a.id), ['k-First', 'k-Second']);
});

test('a save tried again after a failure does not create the same artist twice', async () => {
  const release = [newArtist('First'), newArtist('Second')];
  const made = new Map();
  const names = [];
  let broken = true;
  const create = async (name) => {
    if (name === 'Second' && broken) throw new Error('Network error');
    names.push(name);
    return { id: `k-${name}`, name };
  };
  await assert.rejects(createNewArtists(() => [release], create, made));
  broken = false;
  const created = await createNewArtists(() => [release], create, made);
  assert.deepEqual(names, ['First', 'Second']);
  assert.deepEqual(created(release).map((a) => a.id), ['k-First', 'k-Second']);
});

test('the upload queue takes YouTube videos one at a time, like files', async () => {
  const ran = [];
  let done;
  const finished = new Promise((r) => (done = r));
  const q = createQueue(
    async (item) => {
      ran.push(item.video?.id || item.file.name);
      return { track: { id: `k${ran.length}` } };
    },
    () => q && q.items.every((i) => i.state === 'done') && done(),
  );
  q.addVideos([{ id: 'aaaaaaaaaaa', title: 'One' }, { id: 'bbbbbbbbbbb', title: 'Two' }]);
  await finished;
  assert.deepEqual(ran, ['aaaaaaaaaaa', 'bbbbbbbbbbb']);
  assert.ok(q.items.every((i) => i.key.startsWith('y') && i.result?.track));
});

test('a title typed while the file goes up outlives the end of the upload', () => {
  const upload = (typed) => {
    const row = pendingRow({ key: 'f0-01 raw.flac', state: 'queued' }, '01 raw.flac');
    if (typed !== undefined) row.title = typed;
    const same = finishRow(row, rowFromCatalog({ id: 'k7', title: 'From the tag', album_id: 'k1', duration_ms: 5000 }, 'k1'));
    assert.equal(same, row, 'the row on the page is the same one');
    assert.deepEqual([row.key, row.id, row.durationMs, row.state], ['f0-01 raw.flac', 'k7', 5000, 'done']);
    return row.title;
  };
  assert.equal(upload(), 'From the tag');
  assert.equal(upload('Typed by hand'), 'Typed by hand');
  assert.equal(upload(''), '', 'a field that was cleared to type in is not filled in under the cursor');
  assert.equal(upload('01 raw.flac'), 'From the tag');
});

test('a song that a reload listed before its upload ended is listed once', () => {
  const song = (id) => rowFromCatalog({ id, title: id, album_id: '77' }, '77');
  const waiting = pendingRow({ key: 'f0-b.flac', state: 'uploading' }, 'b.flac');
  const later = pendingRow({ key: 'f1-c.flac', state: 'queued' }, 'c.flac');
  const rows = [song('501'), song('k7'), waiting, later];
  finishRow(waiting, song('k7'));
  assert.deepEqual(withoutTwin(rows, waiting).map((r) => r.key), ['501', 'f0-b.flac', 'f1-c.flac']);
  assert.deepEqual(withLast([{ id: 'k7', title: 'old' }, { id: 'k8' }], { id: 'k7', title: 'new' }), [{ id: 'k8' }, { id: 'k7', title: 'new' }]);
});

test('files dropped while a linked song is looked up stay in the list', async () => {
  let rows = ['first'];
  let answer;
  const next = withFound(() => rows, new Promise((resolve) => (answer = resolve)));
  rows = [...rows, 'dropped meanwhile'];
  answer('linked');
  assert.deepEqual(await next, ['first', 'dropped meanwhile', 'linked']);
});

test('the song window offers a replacement on a Deezer release page, not in the release editor', () => {
  const song = { songId: '501', releaseId: '77' };
  assert.equal(canReplaceSong(song), true);
  assert.equal(canReplaceSong({ ...song, inEditor: true }), false, 'the row has its own, and it is saved with the release');
  assert.equal(canReplaceSong({ ...song, releaseId: null }), false);
  assert.equal(canReplaceSong({ ...song, releaseId: 'k5' }), false);
  assert.equal(canReplaceSong({ ...song, songId: 'k9' }), false);
});

test('rowFromCatalog tells this release\'s own songs from linked ones', () => {
  const deezer = rowFromCatalog({ id: 501, title: 'A', album_id: 77, duration_ms: 1000, artist_id: 5, artist: 'Band' }, '77');
  assert.equal(deezer.catalog, true);
  assert.equal(deezer.other, false);
  assert.deepEqual(deezer.artists, [{ id: '5', name: 'Band', picture_url: null }]);
  assert.equal(isLinked(deezer), true);

  const bonus = rowFromCatalog({ id: 'k12', title: 'Bonus', album_id: '77', contributors: [{ id: 5, name: 'Band' }] }, 77);
  assert.equal(isLinked(bonus), false);
  assert.equal(bonus.artists, null);

  const borrowed = rowFromCatalog({ id: 'k3', title: 'Other', album_id: 'k2', contributors: [{ id: 'k1', name: 'Someone' }] }, '77');
  assert.equal(borrowed.other, true);
  assert.equal(borrowed.catalog, false);
  assert.equal(isLinked(borrowed), true);
});
