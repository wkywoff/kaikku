import { test, mock } from 'node:test';
import assert from 'node:assert/strict';

let address = '/search?q=yea';
global.window = { addEventListener() {} };
global.location = {
  get pathname() {
    return address.split('?')[0];
  },
  get search() {
    return address.slice(address.split('?')[0].length);
  },
};
let steps = 0;
global.history = {
  state: null,
  pushState(state, _title, url) {
    steps++;
    address = url ?? address;
  },
  replaceState(state, _title, url) {
    address = url ?? address;
  },
};

const { navigate } = await import('../src/lib/stores/nav.js');
const { createTypedSearch } = await import('../src/lib/typedSearch.js');

function scene(name, run) {
  test(name, () => {
    mock.timers.enable({ apis: ['setTimeout'] });
    address = '/search?q=yea';
    navigate('/search?q=yeat', { replace: true });
    steps = 0;
    const search = createTypedSearch();
    try {
      run(search);
    } finally {
      search.destroy();
      mock.timers.reset();
    }
  });
}

scene('the search opens when typing pauses', (search) => {
  let query = 'yeat l';
  search.typed(() => query);
  mock.timers.tick(200);
  query = 'yeat ly ';
  search.typed(() => query);
  mock.timers.tick(249);
  assert.equal(address, '/search?q=yeat');
  mock.timers.tick(1);
  assert.equal(address, '/search?q=yeat%20ly');
  assert.equal(steps, 0, 'letters add nothing to the history');
  search.typed(() => 'yeat lyf');
  search.clear();
  mock.timers.tick(1000);
  assert.equal(address, '/search');
});

scene('a result opened right after typing stays open', (search) => {
  search.typed(() => 'yeatr');
  mock.timers.tick(100);
  navigate('/artist/9');
  mock.timers.tick(1000);
  assert.equal(address, '/artist/9');
  assert.equal(steps, 1);
});

scene('a field that is gone searches for nothing', (search) => {
  search.typed(() => 'yeatr');
  search.destroy();
  mock.timers.tick(1000);
  assert.equal(address, '/search?q=yeat');
});
