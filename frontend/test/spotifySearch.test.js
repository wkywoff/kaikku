import { test } from 'node:test';
import assert from 'node:assert/strict';
import { searchWatch, SEARCH_POLLS } from '../src/lib/spotifySearch.js';

const unknown = { spotify_id: '', matched_by: '', checked: false };
const found = { spotify_id: 'abc', matched_by: 'isrc', checked: true };

function editor(answers) {
  const seen = { asked: 0, shown: [] };
  const ask = async () => {
    const answer = answers[Math.min(seen.asked++, answers.length - 1)];
    if (answer instanceof Error) throw answer;
    return answer;
  };
  return { seen, ...searchWatch(ask, (link) => seen.shown.push(link), async () => {}) };
}

test('the editor asks again until Spotify has been searched', async () => {
  const { seen, follow } = editor([unknown, unknown, found]);
  await follow(unknown);
  assert.deepEqual(seen, { asked: 3, shown: [found] });
});

test('a finished search is not asked about again', async () => {
  const { seen, follow } = editor([found]);
  await follow(found);
  assert.deepEqual(seen, { asked: 0, shown: [] });
});

test('one failed request does not end the wait', async () => {
  const { seen, follow } = editor([new Error('offline'), found]);
  await follow(unknown);
  assert.deepEqual(seen, { asked: 2, shown: [found] });
});

test('a search that never ends is reported as failed', async () => {
  const { seen, follow } = editor([unknown]);
  await follow(unknown);
  assert.deepEqual(seen, { asked: SEARCH_POLLS, shown: [{ ...unknown, failed: true }] });
});

test('a closed editor stops asking, even if its first answer comes later', async () => {
  const { seen, follow, close } = editor([found]);
  const running = follow(unknown);
  close();
  await running;
  await follow(unknown);
  assert.deepEqual(seen, { asked: 0, shown: [] });
});

test('a link set by hand meanwhile ends the wait for the old search', async () => {
  const { seen, follow } = editor([unknown, found]);
  const running = follow(unknown);
  await follow({ ...found, matched_by: 'manual' });
  await running;
  assert.deepEqual(seen, { asked: 0, shown: [] });
});
