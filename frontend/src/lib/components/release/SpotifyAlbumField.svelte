<script>
  import { onMount } from 'svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { api } from '../../api.js';
  import { t } from '../../i18n.js';
  import { spotifyAlbumUrl } from '../../links.js';
  import { clearPageCaches } from '../../lru.js';
  import { searchWatch } from '../../spotifySearch.js';
  import { toast } from '../../stores/toast.js';

  export let albumId;

  let state = null;
  let link = '';
  let saved = '';
  let busy = false;
  let error = '';

  const ask = () => api.albumSpotifyLink(albumId);
  const search = searchWatch(ask, (found) => {
    show(found);
    clearPageCaches();
  });

  onMount(() => {
    ask().then(take, () => (state = null));
    return search.close;
  });

  function show(s) {
    const typed = link.trim() !== saved;
    state = s;
    saved = s.spotify_id ? spotifyAlbumUrl(s.spotify_id) : '';
    if (!typed) link = saved;
  }

  function take(s) {
    show(s);
    search.follow(s);
  }

  const HINTS = { upc: 'edit.albumSpotifyByUpc', isrc: 'edit.albumSpotifyByIsrc' };
  $: hint = !state
    ? ''
    : state.matched_by === 'manual'
      ? $t(state.spotify_id ? 'edit.spotifyByHand' : 'edit.albumSpotifyUnlinked')
      : !state.checked
        ? $t(state.failed ? 'edit.spotifySearchFailed' : 'edit.spotifySearching')
        : $t(state.spotify_id ? HINTS[state.matched_by] || 'edit.albumSpotifyByIsrc' : 'edit.albumSpotifyNotFound');

  async function run(action) {
    busy = true;
    error = '';
    try {
      const s = await action();
      link = saved;
      take(s);
      clearPageCaches();
      toast($t('upload.saved'));
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }
</script>

{#if state}
  <section class="card">
    <h2>Spotify <span class="optional">{$t('upload.optional')}</span></h2>
    <div class="field">
      <div class="link-row">
        <input class="input" type="url" inputmode="url" bind:value={link} placeholder={$t('edit.albumSpotifyPlaceholder')} aria-label="Spotify" />
        <button type="button" class="pill outline lg" disabled={busy || link.trim() === saved} on:click={() => run(() => api.setAlbumSpotifyLink(albumId, link.trim()))}>
          {#if busy}<LoaderCircle class="spin" size={16} />{/if}{$t('edit.albumSpotifyApply')}
        </button>
      </div>
      {#if error}<p class="error-text">{error}</p>{/if}
      <small>
        {hint}
        {#if state.matched_by === 'manual'}
          <button type="button" class="text-btn" disabled={busy} on:click={() => run(() => api.resetAlbumSpotifyLink(albumId))}>{$t('edit.spotifyAuto')}</button>
        {/if}
      </small>
    </div>
  </section>
{/if}
