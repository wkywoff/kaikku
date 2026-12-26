<script>
  import { isLocalId } from '../links.js';
  import { sized } from '../imageproxy.js';
  import { longpress, onGrip } from '../longpress.js';
  import { player, formatTime, nowPlaying, isPlaying as playerPlaying } from '../stores/player.js';
  import { link, fromHistory, paths } from '../stores/nav.js';
  import { settings, lang } from '../stores/settings.js';
  import { t } from '../i18n.js';
  import { playRows, playWithSimilar, isCurrentRow } from '../library.js';
  import { likedIds, toggleLike } from '../stores/collection.js';
  import { openMenu } from '../stores/contextMenu.js';
  import { trackMenuItems, trackMenuHeader } from '../trackMenu.js';
  import { fullNumber, shortDate } from '../format.js';
  import { layoutKey, loadHidden, loadWidths, moveBorder, saveHidden, saveWidths, shownColumns, toggleHidden, userCols } from '../trackColumns.js';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import ArtistLinks from './ArtistLinks.svelte';
  import { createEventDispatcher, tick, onDestroy } from 'svelte';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import CirclePlus from '@lucide/svelte/icons/circle-plus';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import Clock3 from '@lucide/svelte/icons/clock-3';
  import GripVertical from '@lucide/svelte/icons/grip-vertical';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import { canEdit } from '../stores/me.js';
  import { onScreen } from '../onScreen.js';
  import { BLOCK, DRAWN_WHOLE, blocksToDraw, rowTops, spaceAround } from '../rowBlocks.js';

  export let rows = [];
  export let showCover = false;
  export let showAlbum = false;
  export let showAdded = false;
  export let showPlays = false;
  export let releaseId = null;

  $: baseKey = layoutKey({ compact: viewCompact, album: showAlbum, added: showAdded, plays: showPlays });
  let hidden = [];
  let hiddenFor = '';
  $: if (baseKey !== hiddenFor) {
    hiddenFor = baseKey;
    hidden = header ? loadHidden(baseKey) : [];
  }
  $: albumCol = showAlbum && !hidden.includes('album');
  $: addedCol = showAdded && !hidden.includes('added');
  $: playsCol = showPlays && !hidden.includes('plays');
  $: durCol = !hidden.includes('duration');
  $: layout = { compact, album: albumCol, added: addedCol, plays: playsCol };
  $: columnsKey = layoutKey(layout) + (durCol ? '' : '+nodur');

  const COLUMN_LABELS = { artist: 'tracks.artist', album: 'tracks.album', added: 'tracks.added', plays: 'tracks.plays', duration: 'tracks.duration' };

  function columnItems() {
    const options = [viewCompact && 'artist', showAlbum && 'album', showAdded && 'added', showPlays && 'plays', 'duration'].filter(Boolean);
    return [
      { heading: $t('tracks.columns') },
      ...options.map((c) => ({
        label: $t(COLUMN_LABELS[c]),
        checked: !hidden.includes(c),
        keepOpen: true,
        onClick: () => {
          hidden = toggleHidden(hidden, c);
          saveHidden(baseKey, hidden);
          return columnItems();
        },
      })),
      { separator: true },
      { label: $t('tracks.columnsReset'), icon: RotateCcw, onClick: resetLayout },
    ];
  }

  function resetLayout() {
    saveWidths(columnsKey, null);
    saveWidths(baseKey, null);
    saveHidden(baseKey, null);
    hidden = [];
    widths = loadWidths(baseKey);
  }
  $: resizable = header ? shownColumns(layout) : [];
  let widths = null;
  let widthsFor = '';
  $: if (columnsKey !== widthsFor) {
    widthsFor = columnsKey;
    widths = loadWidths(columnsKey);
  }
  $: customCols = userCols(resizable, widths);

  let resizing = null;

  function startResize(e, column) {
    if (e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();
    const head = e.currentTarget.closest('.head');
    const px = {};
    for (const c of resizable) px[c] = head.querySelector(`[data-col="${c}"]`)?.getBoundingClientRect().width || 0;
    resizing = { index: resizable.indexOf(column), x: e.clientX, px };
    e.currentTarget.setPointerCapture?.(e.pointerId);
  }

  function moveResize(e) {
    if (!resizing) return;
    widths = moveBorder(resizable, resizing.px, resizing.index, e.clientX - resizing.x);
  }

  function endResize() {
    if (!resizing) return;
    resizing = null;
    if (widths) saveWidths(columnsKey, widths);
  }

  function resetColumns() {
    widths = null;
    saveWidths(columnsKey, null);
  }
  export let numbered = true;
  export let header = true;
  export let view = null;
  export let playlist = null;
  export let context = null;
  export let reorderable = false;
  export let ownEditable = false;
  export let highlight = null;
  export let playSimilar = false;
  export let showAddedBy = false;
  export let queue = null;

  $: mode = view || $settings.trackView;
  $: viewCompact = mode === 'compact';
  $: compact = viewCompact && !hidden.includes('artist');

  $: multiDisc = new Set(rows.map((r) => r.discNo || 1)).size > 1;
  const startsDisc = (list, i) => i === 0 || (list[i - 1].discNo || 1) !== (list[i].discNo || 1);

  const dispatch = createEventDispatcher();
  let editingTrack = null;

  $: current = $nowPlaying;
  let selected = null;
  let listEl;
  let rowsEl;
  let drag = null;

  const HEADER_PX = 450;
  const EAGER_PX = 1700;
  const EAGER_ROWS = 50;
  const HEIGHT_OF = { row: '.row:not(.with-adder)', added: '.row.with-adder', disc: '.disc' };
  const restored = fromHistory();
  const leftAt = (restored && history.state?.scroll) || 0;
  let seen = { top: leftAt - HEADER_PX, bottom: leftAt - HEADER_PX + (globalThis.innerHeight || 900) };
  let heights = { row: rowHeight(view || $settings.trackView), added: 72, disc: 45 };
  let blocks = { first: 0, last: 0 };

  $: tops = rowTops(rows.length, (i) => (multiDisc && startsDisc(rows, i) ? heights.disc : 0) + (showAddedBy && rows[i].addedBy ? heights.added : heights.row));
  $: fitBlocks(tops, !!drag?.active);
  $: space = spaceAround(tops, blocks);
  $: first = blocks.first * BLOCK;
  $: keys = rows.map((row, i) => row.itemId || row.deezerId || row.libraryTrackId || i);
  $: places = new Map(keys.map((key, i) => [key, i]));

  const loadsAtOnce = (i, tops) => restored && (tops.length - 1 <= EAGER_ROWS || Math.abs(tops[i] - leftAt) < EAGER_PX);

  function rowHeight(mode) {
    if (mode !== 'compact') return 56;
    return globalThis.matchMedia?.('(max-width: 768px)').matches ? 48 : 32;
  }

  function fitBlocks(tops, dragging) {
    const next = blocksToDraw(tops, seen, blocks, dragging);
    if (next.first === blocks.first && next.last === blocks.last) return;
    keepFocus();
    blocks = next;
  }

  async function keepFocus() {
    if (!rowsEl?.contains(document.activeElement)) return;
    await tick();
    if (document.activeElement === document.body) listEl.focus({ preventScroll: true });
  }

  function look(part) {
    seen = part;
    fitBlocks(tops, !!drag?.active);
  }

  function measure() {
    const found = { ...heights };
    for (const kind in HEIGHT_OF) {
      const el = rowsEl.querySelector(HEIGHT_OF[kind]);
      if (el) found[kind] = el.getBoundingClientRect().height;
    }
    if (Object.keys(found).some((kind) => Math.abs(found[kind] - heights[kind]) > 0.01)) heights = found;
  }

  $: unavailable = (row) => row.pending || (row.hidden && !$canEdit);

  function play(i) {
    if (unavailable(rows[i])) return;
    if (isCurrentRow(rows[i], current)) player.toggle();
    else if (playSimilar) playWithSimilar(rows[i]);
    else if (queue) playRows(queue, Math.max(queue.indexOf(rows[i]), 0), context);
    else playRows(rows, i, context);
  }

  const fromControl = (e) => e.composedPath().some((el) => el instanceof Element && el.matches('a, button, .grip'));
  const tapToPlay = () => matchMedia('(hover: none)').matches;

  function onRowClick(e, i) {
    if (justDragged) {
      justDragged = false;
      return;
    }
    if (fromControl(e)) return;
    if (tapToPlay()) play(i);
    else selected = i;
  }

  function onRowDblClick(e, i) {
    if (!fromControl(e)) play(i);
  }

  function onKey(e, i) {
    if (e.key === 'Enter') {
      e.preventDefault();
      play(i);
    }
  }

  function onWindowPointer(e) {
    if (selected !== null && listEl && !listEl.contains(e.target)) selected = null;
  }

  let highlighted = null;
  $: if (highlight && highlight !== highlighted && rows.length) showRow(highlight);
  async function showRow(id) {
    const i = rows.findIndex((r) => r.deezerId === id);
    if (i < 0) return;
    highlighted = id;
    selected = i;
    await tick();
    seen = { top: tops[i], bottom: tops[i + 1] };
    fitBlocks(tops, false);
    await tick();
    rowsEl?.querySelectorAll('.row')[i - first]?.scrollIntoView({ block: 'center' });
  }

  let justDragged = false;
  let scrollFrame = 0;
  const DRAG_THRESHOLD = 6;
  const EDGE = 64;

  function onPointerDown(e, i) {
    if (!reorderable || e.button !== 0) return;
    const handle = onGrip(e);
    if (!handle && (e.pointerType !== 'mouse' || fromControl(e))) return;
    drag = { from: i, to: i, y: e.clientY, startY: e.clientY, active: handle, pointerId: e.pointerId };
    if (handle) scrollFrame = requestAnimationFrame(autoScroll);
    window.addEventListener('pointermove', onPointerMove);
    window.addEventListener('pointerup', onPointerUp);
    window.addEventListener('pointercancel', stopDrag);
  }

  function onPointerMove(e) {
    if (!drag || e.pointerId !== drag.pointerId) return;
    if (!drag.active) {
      if (Math.abs(e.clientY - drag.startY) < DRAG_THRESHOLD) return;
      drag.active = true;
      scrollFrame = requestAnimationFrame(autoScroll);
    }
    e.preventDefault();
    drag = { ...drag, y: e.clientY, to: gapAt(e.clientY) };
  }

  function gapAt(y) {
    const els = rowsEl.querySelectorAll('.row');
    for (let k = 0; k < els.length; k++) {
      const r = els[k].getBoundingClientRect();
      if (y < r.top + r.height / 2) return first + k;
    }
    return first + els.length;
  }

  function autoScroll() {
    if (!drag?.active) return;
    const scroller = listEl.closest('main');
    if (scroller) {
      const box = scroller.getBoundingClientRect();
      const dy = drag.y < box.top + EDGE ? -12 : drag.y > box.bottom - EDGE ? 12 : 0;
      if (dy) {
        scroller.scrollTop += dy;
        drag = { ...drag, to: gapAt(drag.y) };
      }
    }
    scrollFrame = requestAnimationFrame(autoScroll);
  }

  function onPointerUp(e) {
    if (!drag || e.pointerId !== drag.pointerId) return;
    const { from, to, active } = drag;
    stopDrag();
    if (!active) return;
    justDragged = e.pointerType === 'mouse';
    const target = to > from ? to - 1 : to;
    if (target !== from) {
      selected = target;
      dispatch('reorder', { from, to: target });
    }
  }

  function stopDrag() {
    drag = null;
    cancelAnimationFrame(scrollFrame);
    window.removeEventListener('pointermove', onPointerMove);
    window.removeEventListener('pointerup', onPointerUp);
    window.removeEventListener('pointercancel', stopDrag);
  }
  onDestroy(stopDrag);

  function rowMenu(e, row) {
    if (drag?.active || onGrip(e)) e.preventDefault();
    else menu(e, row);
  }

  function menu(e, row) {
    if (row.pending) return;
    openMenu(
      e,
      trackMenuItems(row, {
        playlist,
        onRemove: () => dispatch('remove', row),
        onEdit: row.deezerId && ($canEdit || (ownEditable && isLocalId(row.deezerId))) ? () => (editingTrack = row.deezerId) : null,
      }),
      trackMenuHeader(row),
    );
  }
</script>

<svelte:window on:pointerdown={onWindowPointer} />

<div
  class="tracklist"
  class:compact
  class:dense={viewCompact}
  class:with-album={albumCol}
  class:with-added={addedCol}
  class:with-plays={playsCol}
  class:no-dur={!durCol}
  class:custom-cols={!!customCols}
  class:resizing={!!resizing}
  class:reorderable
  class:dragging={drag?.active}
  class:album-numbers={numbered && !showCover}
  style:--user-cols={customCols || null}
  tabindex="-1"
  bind:this={listEl}
>
  {#if header}
    <div class="head">
      <span class="c-num">{numbered ? '#' : ''}</span>
      <span data-col="title">{$t('tracks.title')}</span>
      {#if compact}<span class="c-artist" data-col="artist">{#if resizable.includes('artist')}<span class="col-resize" role="separator" aria-orientation="vertical" aria-label={$t('tracks.resizeColumn')} on:pointerdown={(e) => startResize(e, 'artist')} on:pointermove={moveResize} on:pointerup={endResize} on:pointercancel={endResize} on:dblclick={resetColumns}></span>{/if}{$t('tracks.artist')}</span>{/if}
      {#if albumCol}<span class="c-album" data-col="album">{#if resizable.includes('album')}<span class="col-resize" role="separator" aria-orientation="vertical" aria-label={$t('tracks.resizeColumn')} on:pointerdown={(e) => startResize(e, 'album')} on:pointermove={moveResize} on:pointerup={endResize} on:pointercancel={endResize} on:dblclick={resetColumns}></span>{/if}{$t('tracks.album')}</span>{/if}
      {#if addedCol}<span class="c-added" data-col="added">{#if resizable.includes('added')}<span class="col-resize" role="separator" aria-orientation="vertical" aria-label={$t('tracks.resizeColumn')} on:pointerdown={(e) => startResize(e, 'added')} on:pointermove={moveResize} on:pointerup={endResize} on:pointercancel={endResize} on:dblclick={resetColumns}></span>{/if}{$t('tracks.added')}</span>{/if}
      {#if playsCol}<span class="c-plays" data-col="plays">{#if resizable.includes('plays')}<span class="col-resize" role="separator" aria-orientation="vertical" aria-label={$t('tracks.resizeColumn')} on:pointerdown={(e) => startResize(e, 'plays')} on:pointermove={moveResize} on:pointerup={endResize} on:pointercancel={endResize} on:dblclick={resetColumns}></span>{/if}{$t('tracks.plays')}</span>{/if}
      <span></span>
      <span class="c-dur" title={$t('tracks.duration')}><Clock3 size={16} /></span>
      <span class="c-cols">
        <button type="button" class="icon-btn small cols-btn" title={$t('tracks.columns')} aria-label={$t('tracks.columns')} on:click={(e) => openMenu(e, columnItems())}>
          <ChevronDown size={18} />
        </button>
      </span>
    </div>
  {/if}

  <div class="rows" bind:this={rowsEl} use:onScreen={{ rows, look: rows.length > DRAWN_WHOLE ? look : null, measure }} style:padding-top="{space.above}px" style:padding-bottom="{space.below}px">
    {#each keys.slice(first, blocks.last * BLOCK) as key (key)}
      {@const i = places.get(key)}
      {@const row = rows[i]}
      {@const playing = isCurrentRow(row, current)}
      {@const liked = !!row.deezerId && $likedIds.has(row.deezerId)}
      {#if multiDisc && startsDisc(rows, i)}
        <div class="disc">{$t('tracks.disc', { n: row.discNo || 1 })}</div>
      {/if}
      <div
        class="row"
        class:playing
        class:with-adder={showAddedBy && row.addedBy}
        class:unavailable={unavailable(row)}
        class:selected={selected === i}
        class:lifted={drag?.active && drag.from === i}
        class:drop-before={drag?.active && drag.to === i && drag.to !== drag.from && drag.to !== drag.from + 1}
        class:drop-after={drag?.active && i === rows.length - 1 && drag.to === rows.length && drag.from !== rows.length - 1}
        role="button"
        tabindex="0"
        aria-label={row.title}
        on:click={(e) => onRowClick(e, i)}
        on:dblclick={(e) => onRowDblClick(e, i)}
        on:keydown={(e) => onKey(e, i)}
        on:contextmenu={(e) => rowMenu(e, row)}
        use:longpress={(e) => rowMenu(e, row)}
        on:pointerdown={(e) => onPointerDown(e, i)}
      >
        <span class="c-num">
          <button class="num-btn" tabindex="-1" aria-label={playing && $playerPlaying ? $t('player.pause') : $t('player.play')} on:click={() => play(i)}>
            {#if playing && $playerPlaying}
              <span class="eq" aria-label={$t('tracks.playing')}><i></i><i></i><i></i></span>
            {:else}
              <span class="n num">{numbered ? row.trackNo || i + 1 : ''}</span>
              <svg class="hover-play" viewBox="0 0 24 24" width="14" height="14" aria-hidden="true">
                <path d="M7 3.9v16.2a1 1 0 0 0 1.52.85l13.06-8.1a1 1 0 0 0 0-1.7L8.52 3.05A1 1 0 0 0 7 3.9z" fill="currentColor" />
              </svg>
            {/if}
          </button>
        </span>

        <span class="c-title">
          {#if showCover && !viewCompact}
            {#if row.coverUrl}<img class="cover" src={sized(row.coverUrl, 64)} alt="" loading={loadsAtOnce(i, tops) ? 'eager' : 'lazy'} draggable="false" />{:else}<span class="cover"></span>{/if}
          {/if}
          <span class="text">
            <span class="title-line">
              <span class="title">{row.title}</span>
              {#if row.explicit}<span class="explicit" title={$t('tracks.explicit')}>E</span>{/if}
              {#if row.hidden && $canEdit}<span class="hidden-mark" title={$t('admin.hiddenRelease')}><EyeOff size={14} /></span>{/if}
            </span>
            <span class="artists"><ArtistLinks artists={row.artists} /></span>
            {#if showAddedBy && row.addedBy}<a class="added-by" href={paths.user(row.addedBy)} use:link>{$t('playlist.addedBy', { name: row.addedBy })}</a>{/if}
          </span>
        </span>

        {#if compact}
          <span class="c-artist"><ArtistLinks artists={row.artists} /></span>
        {/if}

        {#if albumCol}
          <span class="c-album">
            {#if row.album?.href}<a href={row.album.href} use:link>{row.album.title}</a>{:else}{row.album?.title ?? ''}{/if}
          </span>
        {/if}

        {#if addedCol}
          <span class="c-added">{shortDate(row.addedAt, $lang)}</span>
        {/if}

        {#if playsCol}
          <span class="c-plays num">{fullNumber(row.plays, $lang)}</span>
        {/if}

        <span class="c-like" class:liked>
          {#if row.deezerId}
            <button
              class="icon-btn small like"
              class:on={liked}
              title={$t(liked ? 'menu.unlike' : 'menu.like')}
              aria-label={$t(liked ? 'menu.unlike' : 'menu.like')}
              aria-pressed={liked}
              on:click|stopPropagation={() => toggleLike(row.deezerId)}
            >
              {#if liked}<CircleCheck size={18} />{:else}<CirclePlus size={18} />{/if}
            </button>
          {/if}
        </span>

        <span class="c-dur num">{row.pending && !row.durationMs ? '' : formatTime((row.durationMs || 0) / 1000)}</span>

        <span class="c-more">
          {#if !row.pending}
            <button class="icon-btn small more" title={$t('menu.more')} aria-label={$t('menu.moreFor', { title: row.title })} on:click={(e) => menu(e, row)}>
              <Ellipsis size={18} />
            </button>
          {/if}
        </span>

        {#if reorderable}
          <span class="grip" aria-hidden="true"><GripVertical size={18} /></span>
        {/if}
      </div>
    {/each}
  </div>
</div>

{#if editingTrack}
  {#await import('./EditDialog.svelte') then m}
    <svelte:component this={m.default} kind="track" deezerId={editingTrack} albumId={releaseId} on:close={() => (editingTrack = null)} on:saved={() => ((editingTrack = null), dispatch('changed'))} />
  {/await}
{/if}

<style>
  .added-by {
    display: block;
    width: fit-content;
    max-width: 100%;
    font-size: 12px;
    color: var(--text-faint);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @media (hover: hover) {
    .added-by:hover {
      color: var(--text);
      text-decoration: underline;
    }
  }
  .tracklist {
    --cols: 40px minmax(0, 1fr) 32px var(--dur-col, 48px) 32px;
  }
  .tracklist:focus-visible {
    outline: none;
  }
  .tracklist.with-album {
    --cols: 40px minmax(0, 4fr) minmax(0, 3fr) 32px var(--dur-col, 48px) 32px;
  }
  .tracklist.compact {
    --cols: 40px minmax(0, 3fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
  }
  .tracklist.compact.with-album {
    --cols: 40px minmax(0, 3fr) minmax(0, 2fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
  }
  @media not all and (max-width: 768px) {
    .tracklist.with-plays {
      --cols: 40px minmax(0, 4fr) minmax(96px, 2fr) 32px var(--dur-col, 48px) 32px;
    }
    .tracklist.compact.with-plays {
      --cols: 40px minmax(0, 3fr) minmax(0, 2fr) minmax(96px, 2fr) 32px var(--dur-col, 48px) 32px;
    }
  }
  .c-plays {
    text-align: left;
    color: var(--text-dim);
    font-size: 14px;
    white-space: nowrap;
  }
  .c-added {
    display: none;
  }
  .tracklist.with-added {
    container-type: inline-size;
  }
  .with-added .col-resize {
    visibility: hidden;
  }
  @container (min-width: 760px) {
    .with-added .c-added {
      display: block;
    }
    .with-added .head,
    .with-added .row {
      --cols: 40px minmax(0, 4fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
    }
    .with-added.with-album .head,
    .with-added.with-album .row {
      --cols: 40px minmax(0, 4fr) minmax(0, 3fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
    }
    .with-added.compact .head,
    .with-added.compact .row {
      --cols: 40px minmax(0, 4fr) minmax(0, 2fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
    }
    .with-added.compact.with-album .head,
    .with-added.compact.with-album .row {
      --cols: 40px minmax(0, 4fr) minmax(0, 2fr) minmax(0, 2fr) minmax(0, 2fr) 32px var(--dur-col, 48px) 32px;
    }
    .tracklist.with-added.custom-cols.custom-cols .head,
    .tracklist.with-added.custom-cols.custom-cols .row {
      --cols: var(--user-cols);
    }
    .with-added .col-resize {
      visibility: visible;
    }
  }
  .dense .artists {
    display: none;
  }
  .tracklist.no-dur {
    --dur-col: 0px;
  }
  .no-dur .c-dur {
    visibility: hidden;
    overflow: hidden;
  }
  .c-cols {
    display: flex;
    justify-content: center;
  }
  .cols-btn {
    opacity: 0;
    transition: opacity 0.15s;
  }
  .head:hover .cols-btn,
  .cols-btn:focus-visible {
    opacity: 1;
  }
  @media (hover: none) {
    .cols-btn {
      opacity: 1;
    }
  }
  .head,
  .row {
    display: grid;
    grid-template-columns: var(--cols);
    align-items: center;
    gap: 12px;
    padding: 0 12px;
  }
  .head {
    height: 36px;
    margin-bottom: 8px;
    border-bottom: 1px solid rgba(255, 255, 255, 0.1);
    color: var(--text-dim);
    font-size: 14px;
  }
  .head > span {
    position: relative;
    font-size: inherit;
    color: inherit;
  }
  .head > span[data-col] {
    overflow: visible;
    white-space: nowrap;
  }
  .col-resize {
    display: none;
  }
  @media not all and (max-width: 768px) {
    .tracklist.custom-cols.custom-cols:not(.with-added) .head,
    .tracklist.custom-cols.custom-cols:not(.with-added) .row {
      --cols: var(--user-cols);
    }
    .col-resize {
      display: block;
      position: absolute;
      top: -8px;
      bottom: -8px;
      left: -10px;
      width: 8px;
      cursor: col-resize;
      touch-action: none;
    }
    .col-resize::after {
      content: '';
      position: absolute;
      top: 8px;
      bottom: 8px;
      left: 3px;
      width: 2px;
      border-radius: 1px;
      background: transparent;
      transition: background 0.15s;
    }
    .head:hover .col-resize::after {
      background: rgba(255, 255, 255, 0.15);
    }
    .col-resize:hover::after,
    .resizing .col-resize::after {
      background: rgba(255, 255, 255, 0.5);
    }
    .tracklist.resizing {
      cursor: col-resize;
      user-select: none;
    }
  }
  .disc {
    padding: 16px 12px 8px;
    color: var(--text-dim);
    font-size: 14px;
    font-weight: 600;
  }
  .row {
    min-height: 56px;
    border-radius: 6px;
    cursor: default;
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
  }
  .dense .row {
    min-height: 32px;
  }
  .row.with-adder {
    padding-top: 6px;
    padding-bottom: 6px;
  }
  .row:focus-visible {
    background: rgba(255, 255, 255, 0.08);
  }
  @media (hover: hover) {
    .row:hover {
      background: rgba(255, 255, 255, 0.08);
    }
  }
  .row.selected {
    background: rgba(255, 255, 255, 0.16);
  }
  .dragging,
  .dragging .row {
    cursor: grabbing;
  }
  .row.lifted {
    opacity: 0.4;
  }
  .row.drop-before {
    box-shadow: inset 0 2px 0 var(--accent);
  }
  .row.drop-after {
    box-shadow: inset 0 -2px 0 var(--accent);
  }
  .grip {
    display: none;
  }
  .num-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    color: inherit;
  }
  .c-num {
    display: flex;
    justify-content: center;
    color: var(--text-dim);
  }
  .c-dur {
    text-align: right;
    justify-self: end;
    display: flex;
  }
  .hover-play {
    display: none;
    color: var(--text);
  }
  @media (hover: hover) {
    .row:hover .n {
      display: none;
    }
    .row:hover .hover-play {
      display: block;
    }
  }
  .c-title {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
  }
  .cover {
    width: 40px;
    height: 40px;
    border-radius: 4px;
    object-fit: cover;
    flex-shrink: 0;
    background: var(--bg-press);
  }
  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .title-line {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .title,
  .artists,
  .c-artist,
  .c-album,
  .c-added {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .title {
    font-size: 16px;
    min-width: 0;
  }
  .row.playing .title {
    color: var(--page-accent, var(--accent));
  }
  .artists,
  .c-artist,
  .c-album,
  .c-added {
    font-size: 13px;
    color: var(--text-dim);
  }
  .compact .c-artist {
    font-size: 14px;
  }
  @media (hover: hover) {
    .c-album a:hover {
      color: var(--text);
      text-decoration: underline;
    }
  }
  .hidden-mark {
    flex-shrink: 0;
    display: inline-flex;
    color: var(--text-dim);
  }
  .row.unavailable {
    opacity: 0.4;
    cursor: default;
  }
  @media (hover: hover) {
    .row.unavailable:hover {
      background: none;
    }
    .row.unavailable:hover .hover-play {
      display: none;
    }
    .row.unavailable:hover .n {
      display: inline;
    }
  }
  .explicit {
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    border-radius: 2px;
    background: rgba(255, 255, 255, 0.6);
    color: #121212;
    font-size: 10px;
    font-weight: 700;
  }
  .c-like,
  .c-more {
    display: flex;
    justify-content: center;
    color: var(--text-dim);
  }
  .icon-btn.small {
    width: 28px;
    height: 28px;
  }
  .like,
  .more {
    opacity: 0;
  }
  .row:focus-within .like,
  .row:focus-within .more,
  .like.on {
    opacity: 1;
  }
  @media (hover: hover) {
    .row:hover .like,
    .row:hover .more {
      opacity: 1;
    }
  }
  .like.on {
    color: var(--ok);
  }

  .eq {
    display: inline-flex;
    align-items: flex-end;
    gap: 2px;
    height: 14px;
  }
  .eq i {
    width: 3px;
    height: 100%;
    background: var(--page-accent, var(--accent));
    animation: eq 0.9s ease-in-out infinite;
    transform-origin: bottom;
  }
  .eq i:nth-child(2) {
    animation-delay: -0.3s;
  }
  .eq i:nth-child(3) {
    animation-delay: -0.6s;
  }
  @keyframes eq {
    0%,
    100% {
      transform: scaleY(0.3);
    }
    50% {
      transform: scaleY(1);
    }
  }

  @media (max-width: 768px) {
    .tracklist,
    .tracklist.with-album,
    .tracklist.compact,
    .tracklist.compact.with-album {
      --cols: minmax(0, 1fr) auto 32px;
    }
    .tracklist.album-numbers {
      --cols: 22px minmax(0, 1fr) auto 32px;
    }
    .head {
      display: none;
    }
    .tracklist:not(.album-numbers) .c-num,
    .c-album,
    .c-artist,
    .c-plays,
    .c-dur {
      display: none;
    }
    .row {
      padding: 0 8px;
      gap: 8px;
    }
    .c-like:not(.liked) {
      width: 0;
      overflow: hidden;
    }
    .num-btn {
      width: 100%;
    }

    .dense .artists {
      display: block;
    }
    .dense .row {
      min-height: 48px;
    }
  }
  @media (max-width: 768px), (hover: none) {
    .artists :global(.artist-link),
    .c-artist :global(.artist-link) {
      pointer-events: none;
    }
  }
  @media (hover: none) {
    .more {
      opacity: 1;
    }
    .reorderable .head {
      grid-template-columns: var(--cols) 32px;
    }
    .reorderable .row {
      grid-template-columns: var(--cols) 32px;
    }
    .grip {
      display: flex;
      align-items: center;
      justify-content: center;
      height: 40px;
      color: var(--text-dim);
      touch-action: none;
    }
  }
</style>
