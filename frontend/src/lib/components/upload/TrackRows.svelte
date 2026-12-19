<script>
  import { createEventDispatcher, onDestroy, tick } from 'svelte';
  import { dropRest, nextPaint, rowStep } from '../../dragDrop.js';
  import { api } from '../../api.js';
  import { t } from '../../i18n.js';
  import { toast } from '../../stores/toast.js';
  import { clearPageCaches } from '../../lru.js';
  import { formatTime } from '../../stores/player.js';
  import { openMenu } from '../../stores/contextMenu.js';
  import { trackIdFrom, isShortDeezerLink } from '../../links.js';
  import { AUDIO_ACCEPT, MAX_AUDIO_BYTES, createQueue, discsOf, rowFromCatalog, isLinked } from '../../uploads.js';
  import ArtistPicker from './ArtistPicker.svelte';
  import AudioDrop from './AudioDrop.svelte';
  import LinkField from './LinkField.svelte';
  import AlignJustify from '@lucide/svelte/icons/align-justify';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import UsersRound from '@lucide/svelte/icons/users-round';
  import FileAudio from '@lucide/svelte/icons/file-audio';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import X from '@lucide/svelte/icons/x';
  import Link2 from '@lucide/svelte/icons/link-2';
  import SquarePlay from '@lucide/svelte/icons/square-play';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Replace from '@lucide/svelte/icons/replace';
  import Disc3 from '@lucide/svelte/icons/disc-3';
  import Plus from '@lucide/svelte/icons/plus';

  export let rows = [];
  export let albumId;
  export let upload;
  export let releaseArtists = [];
  export let invalidTitles = false;
  export let invalid = false;
  export let discs = true;
  export let keepOne = false;
  export let dropHint = '';
  export let uploading = false;

  const dispatch = createEventDispatcher();
  let replaceInput;
  let replaceRow = null;
  let replacing = null;
  let swapLink = '';
  let swapError = '';
  let swapBusy = false;
  let trackLink = '';
  let trackLinkError = '';
  let trackLinkBusy = false;
  let youtubeLink = '';
  let youtubeError = '';
  let youtubeBusy = false;

  const changed = () => ((rows = rows), dispatch('change'));

  const queue = createQueue((item, onProgress, signal) => upload(item, onProgress, signal), syncQueue);
  onDestroy(() => queue.stop());

  function syncQueue() {
    for (const item of queue.items) {
      const row = rows.find((r) => r.key === item.key);
      if (!row || row.id) continue;
      row.state = item.state;
      row.progress = item.progress;
      row.error = item.error;
      if (item.state === 'done' && item.result) dispatch('uploaded', { row, result: item.result });
    }
    rows = rows;
  }
  $: uploading = rows.some((r) => !r.sep && !r.id && r.state !== 'error');

  const pendingRow = (item, title, durationMs) => ({
    key: item.key,
    id: null,
    title,
    durationMs,
    explicit: false,
    artists: null,
    state: item.state,
    progress: 0,
    error: '',
    open: false,
  });

  function queued(add, rowOf) {
    const before = queue.items.length;
    add();
    rows = [...rows, ...queue.items.slice(before).map(rowOf)];
    syncQueue();
  }

  function addFiles(files) {
    const ok = files.filter((file) => file.size <= MAX_AUDIO_BYTES || (toast($t('upload.tooBig', { name: file.name }), 'error'), false));
    if (ok.length) queued(() => queue.add(ok), (item) => pendingRow(item, item.file.name, 0));
  }

  async function addYouTube() {
    youtubeError = '';
    youtubeBusy = true;
    try {
      const { videos } = await api.youtubeListing(youtubeLink.trim());
      if (!videos.length) return (youtubeError = $t('upload.youtubeEmpty'));
      queued(() => queue.addVideos(videos), (item) => pendingRow(item, item.video.title, item.video.duration_ms));
      youtubeLink = '';
    } catch (e) {
      youtubeError = e.message;
    } finally {
      youtubeBusy = false;
    }
  }

  async function trackByLink(text) {
    if (isShortDeezerLink(text)) throw new Error($t('edit.shortLink'));
    const id = trackIdFrom(text);
    if (!id) throw new Error($t('edit.badTrackLink'));
    if (rows.some((r) => r.id === id)) throw new Error($t('edit.trackExists'));
    return rowFromCatalog(await api.discoverTrack(id), albumId);
  }

  async function addExisting() {
    trackLinkError = '';
    trackLinkBusy = true;
    try {
      rows = [...rows, await trackByLink(trackLink)];
      trackLink = '';
      dispatch('change');
    } catch (e) {
      trackLinkError = e.message;
    } finally {
      trackLinkBusy = false;
    }
  }

  function startSwap(row) {
    replacing = row.key;
    swapLink = '';
    swapError = '';
  }

  async function swap(row) {
    swapError = '';
    swapBusy = true;
    try {
      const next = await trackByLink(swapLink);
      rows = rows.map((r) => (r === row ? next : r));
      replacing = null;
      dispatch('change');
    } catch (e) {
      swapError = e.message;
    } finally {
      swapBusy = false;
    }
  }

  function retry(row) {
    const item = queue.items.find((i) => i.key === row.key);
    if (item) queue.retry(item);
  }

  function remove(row) {
    if (!row.id) {
      const item = queue.items.find((i) => i.key === row.key);
      if (item && item.state !== 'error' && item.state !== 'queued') return toast($t('upload.waitUpload'));
      if (item) item.state = 'error';
      rows = rows.filter((r) => r !== row);
      return;
    }
    if (isLinked(row)) {
      rows = rows.filter((r) => r !== row);
      if (replacing === row.key) replacing = null;
      dispatch('change');
      return;
    }
    dispatch('remove', row);
  }

  async function withBusy(row, work) {
    row.busy = true;
    rows = rows;
    try {
      const res = await work();
      row.durationMs = res.duration_ms;
      toast($t('upload.replaced'));
      clearPageCaches();
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      row.busy = false;
      rows = rows;
    }
  }

  function replaceAudio(row, file) {
    if (file.size > MAX_AUDIO_BYTES) return toast($t('upload.tooBig', { name: file.name }), 'error');
    withBusy(row, () => api.replaceTrackAudio(row.id, file));
  }

  function replaceFromYouTube(row) {
    const link = row.youtube?.trim();
    if (link) withBusy(row, () => api.replaceTrackYouTube(row.id, link));
  }

  $: songCount = rows.filter((r) => !r.sep).length;

  function menu(e, row) {
    const items = [];
    if (row.id && isLinked(row)) {
      items.push({ label: $t('edit.trackTitle'), icon: Pencil, onClick: () => dispatch('edit', row) });
      items.push({ label: $t('edit.replaceTrack'), icon: Replace, onClick: () => startSwap(row) });
    } else if (row.id) {
      items.push({ label: $t('upload.trackDetails'), icon: UsersRound, onClick: () => toggleDetails(row) });
      items.push({ label: $t('upload.replaceAudio'), icon: FileAudio, onClick: () => ((replaceRow = row), replaceInput.click()) });
    }
    if (!keepOne || songCount > 1 || !row.id) {
      items.push(
        row.id && isLinked(row)
          ? { label: $t('upload.removeFromRelease'), icon: X, onClick: () => remove(row) }
          : { label: $t('upload.removeTrack'), icon: Trash2, danger: true, onClick: () => remove(row) },
      );
    }
    openMenu(e, items);
  }

  async function toggleDetails(row) {
    row.open = !row.open;
    rows = rows;
    if (row.open && row.id && row.lyrics === undefined) {
      try {
        const { text } = await api.trackLyricsText(row.id);
        row.lyrics = row.lyricsInitial = text;
      } catch {
        row.lyrics = row.lyricsInitial = '';
      }
      rows = rows;
    }
  }

  function ownArtists(row, on) {
    row.artists = on ? releaseArtists.map((a) => ({ ...a })) : null;
    changed();
  }

  $: numbers = new Map(discsOf(rows).map(({ row, disc, n }) => [row.key, { disc, n }]));
  $: lastDisc = Math.max(1, ...[...numbers.values()].map((x) => x.disc));
  $: hasDiscs = rows.some((r) => r.sep);
  function sepDisc(i) {
    const next = rows.slice(i + 1).find((r) => !r.sep);
    return next ? numbers.get(next.key).disc : lastDisc + 1;
  }
  let sepSeq = 0;
  function addDisc() {
    rows = [...rows, { key: `disc-new-${++sepSeq}`, sep: true }];
    dispatch('change');
  }
  function removeDisc(row) {
    rows = rows.filter((r) => r !== row);
    dispatch('change');
  }
  const artistNames = (row) => (row.artists || releaseArtists).map((a) => a.name).join(', ');

  function move(from, to) {
    if (from === to || to < 0 || to >= rows.length) return;
    const next = rows.slice();
    next.splice(to, 0, next.splice(from, 1)[0]);
    rows = next;
    dispatch('change');
  }
  let drag = null;
  function startDrag(e, i) {
    if (e.button !== 0) return;
    e.preventDefault();
    drag = { i, y0: e.clientY, dy: 0, h: rowStep(e.currentTarget.closest('.slot')), id: e.pointerId };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function moveDrag(e) {
    if (drag && e.pointerId === drag.id) drag = { ...drag, dy: e.clientY - drag.y0 };
  }
  let settling = null;
  async function endDrag(e) {
    if (!drag || e.pointerId !== drag.id) return;
    const d = { ...drag, dy: e.clientY - drag.y0 };
    const to = targetOf(d);
    const mine = (settling = { key: rows[d.i].key, dy: dropRest(d, to) });
    drag = null;
    move(d.i, to);
    await tick();
    await nextPaint();
    if (settling === mine) settling = null;
  }
  const targetOf = (d) => (d ? Math.max(0, Math.min(rows.length - 1, d.i + Math.round(d.dy / d.h))) : -1);
  $: target = targetOf(drag);
  function shift(i, d, to) {
    if (!d) return 0;
    if (i === d.i) return d.dy;
    if (d.i < to && i > d.i && i <= to) return -d.h;
    if (d.i > to && i < d.i && i >= to) return d.h;
    return 0;
  }
  function dragKey(e, i) {
    const dir = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
    if (!dir) return;
    e.preventDefault();
    move(i, i + dir);
  }
</script>

<input
  bind:this={replaceInput}
  type="file"
  accept={AUDIO_ACCEPT}
  hidden
  on:change={(e) => {
    const f = e.currentTarget.files[0];
    e.currentTarget.value = '';
    if (f && replaceRow) replaceAudio(replaceRow, f);
  }}
/>

{#if rows.length}
  {#if hasDiscs}<div class="disc-head"><Disc3 size={16} /> {$t('tracks.disc', { n: 1 })}</div>{/if}
  <div class="rows" class:dragging={!!drag} class:settling={!!settling}>
    {#each rows as row, i (row.key)}
      <div
        class="slot"
        class:lifted={drag?.i === i || settling?.key === row.key}
        class:open={row.open || replacing === row.key}
        class:sep={row.sep}
        style:transform={drag ? `translateY(${shift(i, drag, target)}px)` : settling?.key === row.key ? `translateY(${settling.dy}px)` : null}
      >
        <div class="row" class:sep={row.sep}>
          <span
            class="handle"
            role="button"
            tabindex="0"
            aria-label={$t('edit.moveTrack')}
            title={$t('edit.moveTrack')}
            on:pointerdown={(e) => startDrag(e, i)}
            on:pointermove={moveDrag}
            on:pointerup={endDrag}
            on:pointercancel={endDrag}
            on:keydown={(e) => dragKey(e, i)}><AlignJustify size={18} /></span
          >
          {#if row.sep}
          <span class="disc-name"><Disc3 size={18} /> {$t('tracks.disc', { n: sepDisc(i) })}</span>
          <button type="button" class="icon-btn" title={$t('upload.removeDisc')} aria-label={$t('upload.removeDisc')} on:click={() => removeDisc(row)}>
            <X size={18} />
          </button>
          {:else}
          <span class="n num">{numbers.get(row.key)?.n ?? i + 1}</span>
          <div class="main">
            {#if row.id && isLinked(row)}
              <span class="title fixed">{row.title}</span>
              <span class="who">{artistNames(row)}{#if row.other}{' • '}<em>{$t('edit.otherRelease')}</em>{/if}</span>
            {:else}
              <input
                class="title"
                class:missing={invalidTitles && row.id && !row.title.trim()}
                type="text"
                maxlength="300"
                placeholder={$t('upload.trackTitle')}
                aria-label={$t('upload.trackTitleN', { n: i + 1 })}
                bind:value={row.title}
                on:input={() => dispatch('change')}
              />
              {#if row.id}
                <button type="button" class="who" on:click={() => toggleDetails(row)}>
                  {row.artists ? artistNames(row) : $t('upload.asRelease', { names: artistNames(row) || '—' })}
                </button>
              {:else if row.state === 'error'}
                <span class="status err"><CircleAlert size={14} /> {row.error || $t('upload.failed')}</span>
              {:else}
                <span class="status">
                  {#if row.state === 'uploading'}
                    <span class="bar"><span style:width="{Math.round(row.progress * 100)}%"></span></span>
                    {$t('upload.uploadingPct', { pct: Math.round(row.progress * 100) })}
                  {:else if row.state === 'processing'}
                    <LoaderCircle class="spin" size={14} /> {$t('upload.processing')}
                  {:else}
                    {$t('upload.queued')}
                  {/if}
                </span>
              {/if}
            {/if}
          </div>
          {#if row.id && isLinked(row)}
            <span class="e on" class:ghost={!row.explicit} title={row.explicit ? $t('upload.explicitHint') : null}>E</span>
            <span class="dur num">{formatTime((row.durationMs || 0) / 1000)}</span>
            <button type="button" class="icon-btn pencil" title={$t('edit.trackTitle')} aria-label={$t('edit.trackTitle')} on:click={() => dispatch('edit', row)}>
              <Pencil size={18} />
            </button>
          {:else if row.id}
            <button
              type="button"
              class="e"
              class:on={row.explicit}
              aria-pressed={row.explicit}
              title={$t('upload.explicitHint')}
              on:click={() => ((row.explicit = !row.explicit), changed())}>E</button
            >
            <span class="dur num">{formatTime((row.durationMs || 0) / 1000)}</span>
            {#if row.busy}
              <span class="ok busy" title={$t('upload.processing')}><LoaderCircle class="spin" size={16} /></span>
            {:else}
              <span class="ok" title={$t('upload.ready')}><CircleCheck size={16} /></span>
            {/if}
          {:else if row.state === 'error'}
            <button type="button" class="icon-btn" title={$t('upload.retry')} aria-label={$t('upload.retry')} on:click={() => retry(row)}>
              <RotateCw size={18} />
            </button>
          {/if}
          <button type="button" class="icon-btn" title={$t('menu.more')} aria-label={$t('menu.moreFor', { title: row.title })} on:click={(e) => menu(e, row)}>
            <Ellipsis size={20} />
          </button>
          {/if}
        </div>
        {#if replacing === row.key}
          <div class="swap field">
            <div class="link-row">
              <!-- svelte-ignore a11y_autofocus -->
              <input class="input" type="text" bind:value={swapLink} placeholder={$t('edit.trackLink')} aria-label={$t('edit.replaceTrack')} autofocus
                on:keydown={(e) => (e.key === 'Enter' && (e.preventDefault(), swap(row))) || (e.key === 'Escape' && (replacing = null))} />
              <button type="button" class="pill outline lg" disabled={!swapLink.trim() || swapBusy} on:click={() => swap(row)}>
                {#if swapBusy}<LoaderCircle class="spin" size={16} />{/if}{$t('edit.replace')}
              </button>
              <button type="button" class="icon-btn" title={$t('album.close')} aria-label={$t('album.close')} on:click={() => (replacing = null)}><X size={18} /></button>
            </div>
            {#if swapError}<p class="error-text">{swapError}</p>{:else}<small>{$t('edit.swapHint')}</small>{/if}
          </div>
        {/if}
        {#if row.open && row.id && !isLinked(row) && !row.sep}
          <div class="details">
            <label class="check">
              <input type="checkbox" checked={!!row.artists} on:change={(e) => ownArtists(row, e.currentTarget.checked)} />
              <span>{$t('upload.ownTrackArtists')}<small>{$t('upload.ownTrackArtistsHint')}</small></span>
            </label>
            {#if row.artists}
              <ArtistPicker bind:artists={row.artists} inputId="track-artists-{row.key}" label={$t('upload.trackArtists')} on:change={changed} />
            {/if}
            <label class="lyrics">
              <span>{$t('upload.lyrics')}<small>{$t('upload.lyricsHint')}</small></span>
              {#if row.lyrics === undefined}
                <LoaderCircle class="spin" size={16} />
              {:else}
                <textarea class="input" rows="6" maxlength="60000" bind:value={row.lyrics} on:input={() => dispatch('change')}></textarea>
              {/if}
            </label>
            <div class="youtube">
              <span>{$t('upload.replaceFromYouTube')}<small>{$t('upload.replaceFromYouTubeHint')}</small></span>
              <div class="link-row">
                <input class="input" type="url" inputmode="url" bind:value={row.youtube} placeholder={$t('upload.youtubeVideoPlaceholder')} aria-label={$t('upload.replaceFromYouTube')} />
                <button type="button" class="pill outline lg" disabled={!row.youtube?.trim() || row.busy} on:click={() => replaceFromYouTube(row)}>
                  {#if row.busy}<LoaderCircle class="spin" size={16} />{/if}{$t('upload.replaceShort')}
                </button>
              </div>
            </div>
          </div>
        {/if}
      </div>
    {/each}
  </div>
  {#if discs && rows.some((r) => !r.sep) && !rows[rows.length - 1].sep}
    <button type="button" class="add-disc" title={$t('upload.addDiscHint')} on:click={addDisc}>
      <Plus size={16} /> {$t('upload.addDisc', { n: lastDisc + 1 })}
    </button>
  {/if}
{/if}

<div class="upload" class:alone={!rows.length}>
  <AudioDrop hint={dropHint} invalid={invalid && !rows.length} on:files={(e) => addFiles(e.detail)} on:rejected={() => toast($t('upload.notAudio'), 'error')} />
</div>

<div class="links">
  <LinkField id="existing-track" icon={Link2} label={$t('upload.addExisting')} hint={$t('upload.addExistingHint')} placeholder={$t('edit.trackLink')}
    bind:value={trackLink} error={trackLinkError} busy={trackLinkBusy} on:submit={addExisting} />
  <LinkField id="youtube-link" icon={SquarePlay} label={$t('upload.fromYouTube')} hint={$t('upload.fromYouTubeHint')} placeholder={$t('upload.youtubePlaceholder')} url
    bind:value={youtubeLink} error={youtubeError} busy={youtubeBusy} on:submit={addYouTube} />
</div>

<style>
  .rows {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .upload {
    margin: 16px 0 20px;
  }
  .upload.alone {
    margin-top: 0;
  }
  .links {
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  .swap {
    padding: 10px 8px 12px 68px;
  }
  .swap small {
    margin-top: 0;
  }
  .error-text {
    margin: 0;
  }
  .slot {
    position: relative;
    border-radius: 6px;
    background: var(--surface);
    transition: transform 0.15s ease;
  }
  .slot.sep {
    background: transparent;
  }
  .slot.open {
    z-index: 2;
  }
  .dragging .slot.lifted,
  .settling .slot {
    transition: none;
  }
  .slot.lifted {
    z-index: 3;
  }
  .lifted .row {
    background: var(--raised-hover);
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.45);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 62px;
    padding: 4px 4px 4px 0;
    border-radius: 6px;
    background: var(--raised);
  }
  .row.sep {
    background: transparent;
    box-shadow: inset 0 -1px 0 var(--border);
    border-radius: 0;
  }
  .lifted .row.sep {
    background: var(--raised-hover);
    border-radius: 6px;
  }
  .disc-name,
  .disc-head {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
    font-weight: 700;
    color: var(--text-dim);
  }
  .disc-name {
    flex: 1;
    min-width: 0;
    padding-left: 8px;
  }
  .disc-head {
    margin: 16px 0 4px;
    padding-left: 54px;
  }
  .add-disc {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-top: 10px;
    padding: 6px 10px;
    border-radius: 999px;
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  @media (hover: hover) {
    .add-disc:hover {
      color: var(--text);
      background: rgba(255, 255, 255, 0.06);
    }
  }
  .handle {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 48px;
    flex-shrink: 0;
    color: var(--text-dim);
    cursor: grab;
    touch-action: none;
  }
  .dragging .handle {
    cursor: grabbing;
  }
  .n {
    width: 22px;
    flex-shrink: 0;
    text-align: right;
    color: var(--text-dim);
  }
  .main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding-left: 8px;
  }
  .title {
    height: 34px;
    padding: 0 8px;
    border-radius: 4px;
    border: 1px solid transparent;
    background: transparent;
    color: var(--text);
    font-size: 15px;
    font-family: inherit;
  }
  @media (hover: hover) {
    .title:hover {
      background: var(--raised-hover);
    }
  }
  .title:focus {
    outline: none;
    border-color: var(--field-line);
    background: var(--field-focus);
  }
  .title.missing {
    border-color: var(--danger);
  }
  .title.fixed {
    display: block;
    line-height: 34px;
    border: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @media (hover: hover) {
    .title.fixed:hover {
      background: transparent;
    }
  }
  .who em {
    font-style: normal;
    color: var(--accent);
  }
  .who,
  .status {
    display: inline-flex;
    line-height: 17px;
    align-items: center;
    gap: 6px;
    padding: 0 8px;
    font-size: 13px;
    color: var(--text-dim);
    text-align: left;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @media (hover: hover) {
    .who:hover {
      color: var(--text);
      text-decoration: underline;
    }
  }
  .status.err {
    color: var(--danger);
    white-space: normal;
  }
  .bar {
    width: 120px;
    height: 4px;
    border-radius: 2px;
    background: var(--line);
    overflow: hidden;
    flex-shrink: 0;
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--text);
    transition: width 0.2s;
  }
  .e {
    width: 26px;
    height: 22px;
    border-radius: 3px;
    border: 1px solid var(--line);
    color: var(--text-faint);
    font-size: 12px;
    font-weight: 700;
    flex-shrink: 0;
  }
  span.e {
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .e.on {
    background: var(--text-dim);
    border-color: var(--text-dim);
    color: var(--bg);
  }
  .dur {
    width: 44px;
    text-align: right;
    color: var(--text-dim);
    font-size: 14px;
    flex-shrink: 0;
  }
  .ok {
    display: inline-flex;
    color: var(--ok);
    flex-shrink: 0;
  }
  .ok.busy {
    color: var(--text-dim);
  }
  .e.ghost {
    visibility: hidden;
  }
  .details {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 12px 12px 16px 70px;
  }
  .check {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    font-size: 14px;
    cursor: pointer;
  }
  .check input {
    margin-top: 3px;
  }
  small {
    display: block;
    color: var(--text-dim);
    font-size: 12px;
    margin-top: 2px;
  }
  .lyrics,
  .youtube {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 14px;
  }
  .youtube small {
    display: block;
    color: var(--text-dim);
    font-size: 12px;
  }
  .youtube .link-row {
    display: flex;
    gap: 8px;
  }
  .youtube .link-row .input {
    flex: 1;
    min-width: 0;
  }
  @media (max-width: 560px) {
    .details,
    .swap {
      padding-left: 12px;
    }
    .pencil {
      display: none;
    }
    .dur {
      display: none;
    }
    .bar {
      width: 64px;
    }
  }
</style>
