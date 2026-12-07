<script context="module">
  const memory = { kind: 'artist', query: '' };
</script>

<script>
  import { createEventDispatcher, onDestroy } from 'svelte';
  import { api } from '../../api.js';
  import { t } from '../../i18n.js';
  import { lang } from '../../stores/settings.js';
  import { navStore, paths, link } from '../../stores/nav.js';
  import { playlists } from '../../stores/collection.js';
  import { artistPages } from '../../artistCache.js';
  import { sized } from '../../imageproxy.js';
  import { recordCategory, recordTypeLabel, releasesCount, tracksCount, year as yearText } from '../../format.js';
  import { releaseYears } from '../../tierlist/model.js';
  import { releaseItem, pickReleases, albumTracks, playlistTracks, artistTracks } from '../../tierlist/source.js';
  import PageHead from '../PageHead.svelte';
  import Segmented from '../Segmented.svelte';
  import CardGrid from '../CardGrid.svelte';
  import MediaCard from '../MediaCard.svelte';
  import Artwork from '../Artwork.svelte';
  import EmptyState from '../EmptyState.svelte';
  import Skeleton from '../Skeleton.svelte';
  import Search from '@lucide/svelte/icons/search';
  import UserRound from '@lucide/svelte/icons/user-round';

  const dispatch = createEventDispatcher();
  const CATEGORIES = ['album', 'ep', 'single'];
  const CATEGORY_LABELS = { album: 'disc.album', ep: 'disc.ep', single: 'disc.single' };
  const SEARCH_DELAY = 250;

  let kind = memory.kind;
  let query = memory.query;
  $: memory.kind = kind;
  $: memory.query = query;

  let destroyed = false;
  onDestroy(() => {
    destroyed = true;
    clearTimeout(debounce);
    controller?.abort();
  });

  let results = null;
  let searchError = '';
  let debounce;
  let controller;
  $: search(kind, query.trim());
  function search(k, q) {
    clearTimeout(debounce);
    controller?.abort();
    searchError = '';
    if (k === 'playlist' || !q) {
      results = null;
      return;
    }
    debounce = setTimeout(async () => {
      const mine = (controller = new AbortController());
      try {
        const found = await api.search(q, { signal: mine.signal });
        if (controller === mine) results = found;
      } catch (e) {
        if (controller === mine && e.name !== 'AbortError') searchError = e.message;
      }
    }, SEARCH_DELAY);
  }
  $: found = !results ? [] : kind === 'artist' ? results.artists || [] : results.albums || [];
  $: allPlaylists = [...$playlists.mine, ...$playlists.others];

  $: source = $navStore.source;
  let artist = null;
  let albums = [];
  let error = '';
  let seq = 0;
  $: open(source);

  async function open(src) {
    const my = ++seq;
    error = '';
    artist = null;
    albums = [];
    progress = null;
    if (!src) return;
    try {
      if (src.kind === 'artist') {
        const data = artistPages.get(src.id) || (await api.discoverArtist(src.id));
        if (my !== seq) return;
        artistPages.set(src.id, data);
        ({ artist, albums } = data);
        year = null;
        types = [...CATEGORIES];
      } else if (src.kind === 'album') {
        const { album, items } = await albumTracks(src.id);
        if (my === seq) pick({ kind: 'album', id: src.id, name: album.title }, album.title, items);
      } else {
        const { playlist, items } = await playlistTracks(src.id);
        if (my === seq) pick({ kind: 'playlist', id: src.id, name: playlist.title }, playlist.title, items);
      }
    } catch (e) {
      if (my === seq) error = e.message;
    }
  }

  function pick(src, title, items) {
    if (!items.length) {
      error = $t('tier.nothing');
      return;
    }
    dispatch('pick', { source: src, title, items });
  }

  let what = 'releases';
  let year = null;
  let types = [...CATEGORIES];
  let progress = null;

  $: years = releaseYears(albums);
  $: present = CATEGORIES.filter((c) => albums.some((a) => recordCategory(a.record_type) === c));
  $: activeTypes = types.filter((c) => present.includes(c));
  $: ofTypes = pickReleases(albums, { types: activeTypes });
  $: chosen = pickReleases(ofTypes, { year });

  function toggleType(c) {
    if (!types.includes(c)) types = [...types, c];
    else if (activeTypes.length > 1) types = types.filter((x) => x !== c);
  }

  async function next() {
    const my = seq;
    const titleKey = `${what === 'tracks' ? 'tier.titleTracks' : 'tier.titleReleases'}${year ? 'Year' : ''}`;
    const title = $t(titleKey, { name: artist.name, year });
    const src = { kind: 'artist', id: String(artist.id), name: artist.name, what, year };
    if (what === 'releases') {
      pick(src, title, chosen.map(releaseItem));
      return;
    }
    error = '';
    progress = { done: 0, total: ofTypes.length };
    const items = await artistTracks(artist.id, ofTypes, {
      onProgress: (done, total) => my === seq && (progress = { done, total }),
      cancelled: () => destroyed || my !== seq,
    });
    if (destroyed || my !== seq) return;
    progress = null;
    pick(src, title, items.filter((item) => !year || item.year === year));
  }

  const albumSubtitle = (a) => [yearText(a.release_date), recordTypeLabel(a.record_type, $lang), a.artist_name].filter(Boolean).join(' • ');
</script>

<PageHead title={$t('tier.title')} intro={source ? '' : $t('tier.intro')} />

{#if source}
  {#if error}
    <p class="error-text">{error}</p>
    <a class="pill" href={paths.tierlist()} use:link>{$t('tier.change')}</a>
  {:else if artist}
    <div class="chosen">
      <span class="pic">
        {#if artist.picture_url}<img src={sized(artist.picture_url, 120)} alt="" />{:else}<UserRound size={28} />{/if}
      </span>
      <div class="chosen-text">
        <div class="name">{artist.name}</div>
        <a class="text-btn" href={paths.tierlist()} use:link>{$t('tier.change')}</a>
      </div>
    </div>

    <div class="options">
      <section>
        <h2>{$t('tier.what')}</h2>
        <Segmented
          options={[
            ['releases', $t('tier.releases')],
            ['tracks', $t('tier.tracks')],
          ]}
          value={what}
          label={$t('tier.what')}
          on:change={(e) => (what = e.detail)}
        />
      </section>
      {#if years.length > 1}
        <section>
          <h2>{$t('tier.year')}</h2>
          <div class="pills">
            <button class="pill" class:active={!year} on:click={() => (year = null)}>{$t('tier.allYears')}</button>
            {#each years as y (y)}
              <button class="pill" class:active={year === y} on:click={() => (year = y)}>{y}</button>
            {/each}
          </div>
        </section>
      {/if}
      {#if present.length > 1}
        <section>
          <h2>{$t('tier.types')}</h2>
          <div class="pills">
            {#each present as c (c)}
              <button class="pill" class:active={activeTypes.includes(c)} aria-pressed={activeTypes.includes(c)} on:click={() => toggleType(c)}>{$t(CATEGORY_LABELS[c])}</button>
            {/each}
          </div>
        </section>
      {/if}
    </div>

    {#if progress}
      <div class="progress" role="status">
        <span>{$t('tier.loadingTracks', { done: progress.done, total: releasesCount(progress.total, $lang) })}</span>
        <div class="bar"><div style:width="{progress.total ? (progress.done / progress.total) * 100 : 0}%"></div></div>
      </div>
    {:else}
      <div class="next">
        <button class="pill primary lg" disabled={!chosen.length} on:click={next}>{$t('tier.next')}</button>
        <span class="muted">{chosen.length ? releasesCount(chosen.length, $lang) : $t('tier.nothing')}</span>
      </div>
    {/if}
  {:else}
    <Skeleton kind="rows" />
  {/if}
{:else}
  <div class="picker">
    <Segmented
      options={['artist', 'album', 'playlist'].map((k) => [k, $t(`tier.kind.${k}`)])}
      value={kind}
      label={$t('tier.title')}
      on:change={(e) => (kind = e.detail)}
    />
    {#if kind !== 'playlist'}
      <label class="search">
        <Search size={20} />
        <!-- svelte-ignore a11y_autofocus -->
        <input
          type="search"
          bind:value={query}
          placeholder={$t(kind === 'artist' ? 'tier.searchArtist' : 'tier.searchAlbum')}
          aria-label={$t(kind === 'artist' ? 'tier.searchArtist' : 'tier.searchAlbum')}
          autocomplete="off"
          spellcheck="false"
          autofocus
        />
      </label>
    {/if}
  </div>

  {#if kind === 'playlist'}
    {#if allPlaylists.length}
      <CardGrid>
        {#each allPlaylists as p (p.id)}
          <MediaCard href={paths.tierlist('playlist', p.id)} title={p.title} subtitle={tracksCount(p.track_count, $lang)}>
            <Artwork slot="art" images={p.covers} iconSize={48} />
          </MediaCard>
        {/each}
      </CardGrid>
    {:else}
      <EmptyState title={$t('tier.noPlaylists')} />
    {/if}
  {:else if searchError}
    <p class="error-text">{searchError}</p>
  {:else if results && !found.length}
    <EmptyState title={$t('tier.noResults')} />
  {:else if found.length}
    <CardGrid>
      {#each found as item (item.id)}
        {#if kind === 'artist'}
          <MediaCard href={paths.tierlist('artist', item.id)} image={item.picture_url} title={item.name} subtitle={$t('artist.kind')} round />
        {:else}
          <MediaCard href={paths.tierlist('album', item.id)} image={item.cover_url} title={item.title} subtitle={albumSubtitle(item)} />
        {/if}
      {/each}
    </CardGrid>
  {/if}
{/if}

<style>
  .picker {
    display: flex;
    flex-direction: column;
    gap: 16px;
    margin-bottom: 24px;
  }
  .search {
    max-width: 480px;
    height: 48px;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 0 14px;
    border-radius: 999px;
    background: var(--bg-card);
    color: var(--text-dim);
    border: 1px solid transparent;
    cursor: text;
  }
  .search:focus-within {
    border-color: var(--text);
    color: var(--text);
  }
  .search input {
    flex: 1;
    min-width: 0;
    height: 100%;
    background: none;
    border: none;
    outline: none;
    font-size: 16px;
  }
  .search input::placeholder {
    color: var(--text-dim);
  }
  .chosen {
    display: flex;
    align-items: center;
    gap: 16px;
    margin-bottom: 24px;
  }
  .pic {
    width: 72px;
    height: 72px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 50%;
    overflow: hidden;
    background: var(--bg-card);
    color: var(--text-dim);
  }
  .pic img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .chosen-text {
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
  }
  .name {
    font-family: var(--font-display);
    font-size: 24px;
    font-weight: 700;
    letter-spacing: -0.02em;
    overflow-wrap: anywhere;
  }
  .options {
    display: flex;
    flex-direction: column;
    gap: 24px;
    margin-bottom: 32px;
  }
  .options h2 {
    margin-bottom: 10px;
    font-size: 16px;
  }
  .pills {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .next {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 16px;
  }
  .progress {
    max-width: 480px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    color: var(--text-dim);
    font-size: 14px;
  }
  .bar {
    height: 4px;
    border-radius: 2px;
    background: var(--bg-press);
    overflow: hidden;
  }
  .bar div {
    height: 100%;
    background: var(--text);
    transition: width 0.2s;
  }
  @media (max-width: 768px) {
    .search {
      max-width: none;
    }
  }
</style>
