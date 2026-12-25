<script>
  import { onMount, onDestroy, createEventDispatcher } from 'svelte';
  import { api } from '../api.js';
  import { t } from '../i18n.js';
  import { addedPartly, refreshPlaylists } from '../stores/collection.js';
  import { toast } from '../stores/toast.js';
  import { createSongAdder } from '../songAdder.js';
  import { artistParts, parseTrackList, spotifyLink } from '../importList.js';
  import { insist, isUnchecked, matchSongs } from '../importMatch.js';
  import Dialog from './Dialog.svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import FileUp from '@lucide/svelte/icons/file-up';

  const dispatch = createEventDispatcher();
  const ALBUMS_BATCH = 300;

  let step = 'input';
  let text = '';
  let error = '';
  let busy = false;
  let source = null;
  let tracks = [];
  let matches = [];
  let done = 0;
  let settling = 0;
  let title = '';
  let canceled = false;
  let fileInput;
  let textarea;

  $: found = matches.filter(Boolean);
  $: missing = tracks.filter((_, i) => matches[i] === null);
  $: unchecked = tracks.filter((_, i) => isUnchecked(matches[i]));

  onMount(() => {
    textarea?.focus();
  });
  onDestroy(() => (canceled = true));

  function close() {
    canceled = true;
    dispatch('close');
  }

  async function readFile(e) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (file) text = await file.text();
  }

  async function start() {
    error = '';
    busy = true;
    created = null;
    adder = null;
    try {
      const link = spotifyLink(text);
      if (link) {
        const list = await api.importSpotify(link);
        source = { title: list.title, spotify: true, truncated: list.truncated };
        tracks = list.tracks;
      } else {
        source = { title: '', spotify: false, truncated: false };
        tracks = parseTrackList(text);
      }
      if (!tracks.length) {
        error = $t('import.nothing');
        return;
      }
      title = source.title || $t('import.defaultTitle');
      matches = [];
      await match();
    } catch (e) {
      error = e.message;
      step = 'input';
    } finally {
      busy = false;
    }
  }

  const stopped = () => canceled;

  async function match() {
    step = 'matching';
    matches = await matchSongs(tracks, matches, { stopped, onProgress: (n) => (done = n) });
    if (canceled) return;
    if (matches.filter(Boolean).length > 1) {
      step = 'settling';
      await settleAlbums();
    }
    if (!canceled) step = 'done';
  }

  async function settleAlbums() {
    const parts = artistParts(matches, ALBUMS_BATCH);
    for (const [n, part] of parts.entries()) {
      if (canceled) return;
      settling = (n + 1) / parts.length;
      const settled = await insist(() => api.importAlbums(part.map((i) => matches[i])), stopped);
      if (!settled) return;
      part.forEach((i, k) => (matches[i] = settled.matches[k] || matches[i]));
    }
  }

  async function checkAgain() {
    busy = true;
    error = '';
    try {
      await match();
    } finally {
      busy = false;
    }
  }

  let created = null;
  let adder = null;

  async function create() {
    busy = true;
    error = '';
    try {
      const ids = [...new Set(found.map((m) => m.id))];
      created ||= await api.createPlaylist({
        title: title.trim() || $t('import.defaultTitle'),
        description: source.spotify ? $t('import.fromSpotify') : '',
      });
      adder ||= createSongAdder(created.id, ids, { download: false, skipExisting: true });
      step = 'adding';
      done = ids.length - adder.left;
      await adder.run((n) => (done = n));
      await refreshPlaylists();
      if (adder.skipped) toast(addedPartly(created, adder), 'error', 6000);
      dispatch('created', created);
    } catch (e) {
      error = e.message;
      step = 'done';
    } finally {
      busy = false;
    }
  }

  const label = (tr) => [tr.artists?.join(', '), tr.title].filter(Boolean).join(' — ');
</script>

<Dialog title={$t('import.title')} locked={busy && step !== 'matching' && step !== 'settling'} keepOnBackdrop={busy} on:close={close}>
  {#if step === 'input'}
    <p class="hint">{$t('import.hint')}</p>
    <textarea class="input" bind:this={textarea} bind:value={text} rows="7" placeholder={$t('import.placeholder')} disabled={busy}></textarea>
    <div class="row">
      <button type="button" class="text-btn" on:click={() => fileInput.click()} disabled={busy}><FileUp size={16} /> {$t('import.csv')}</button>
      <input bind:this={fileInput} type="file" accept=".csv,.txt,text/csv,text/plain" hidden on:change={readFile} />
      <div class="spacer"></div>
      <button type="button" class="pill primary lg" on:click={start} disabled={busy || !text.trim()}>
        {#if busy}<LoaderCircle class="spin" size={16} />{/if}
        {$t('import.find')}
      </button>
    </div>
  {:else if step === 'matching'}
    <p>{$t('import.matching', { done, total: tracks.length })}</p>
    <div class="bar"><div style="width: {(done / tracks.length) * 100}%"></div></div>
  {:else if step === 'settling'}
    <p>{$t('import.settling')}</p>
    <div class="bar"><div style="width: {settling * 100}%"></div></div>
  {:else if step === 'adding'}
    <p>{$t('import.adding', { done, total: adder.total })}</p>
    <div class="bar"><div style="width: {(done / adder.total) * 100}%"></div></div>
  {:else}
    <p class="summary">{$t('import.found', { found: found.length, total: tracks.length })}</p>
    {#if source.truncated}<p class="hint warn">{$t('import.truncated')}</p>{/if}
    <label>
      <span>{$t('playlist.name')}</span>
      <input class="input" type="text" bind:value={title} maxlength="300" />
    </label>
    {#each [['import.missing', missing], ['import.unchecked', unchecked]] as [text, songs]}
      {#if songs.length}
        <details>
          <summary>{$t(text, { n: songs.length })}</summary>
          <ul>
            {#each songs.slice(0, 100) as tr}<li>{label(tr)}</li>{/each}
          </ul>
        </details>
      {/if}
    {/each}
    {#if unchecked.length && !created}
      <div class="row">
        <p class="hint warn">{$t('import.uncheckedHint')}</p>
        <div class="spacer"></div>
        <button type="button" class="text-btn" on:click={checkAgain} disabled={busy}>{$t('import.checkAgain')}</button>
      </div>
    {/if}
    <div class="row">
      <div class="spacer"></div>
      <button type="button" class="pill primary lg" on:click={create} disabled={busy || !found.length}>
        {#if busy}<LoaderCircle class="spin" size={16} />{/if}
        {$t('import.create')}
      </button>
    </div>
  {/if}

  {#if error}<p class="error-text">{error}</p>{/if}
</Dialog>

<style>
  p {
    margin: 0;
  }
  .hint {
    color: var(--text-dim);
    font-size: 14px;
  }
  .warn {
    color: var(--warn);
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .spacer {
    flex: 1;
  }
  .bar {
    height: 6px;
    border-radius: 3px;
    background: rgba(255, 255, 255, 0.15);
    overflow: hidden;
  }
  .bar div {
    height: 100%;
    background: var(--accent);
    transition: width 0.3s;
  }
  .summary {
    font-size: 18px;
    font-weight: 700;
  }
  details {
    font-size: 14px;
    color: var(--text-dim);
  }
  summary {
    cursor: pointer;
  }
  ul {
    margin: 8px 0 0;
    padding-left: 18px;
    max-height: 180px;
    overflow-y: auto;
  }
</style>
