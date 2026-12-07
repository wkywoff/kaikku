<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n.js';
  import { lang } from '../../stores/settings.js';
  import { openMenu } from '../../stores/contextMenu.js';
  import { toast } from '../../stores/toast.js';
  import { player, nowPlaying, isPlaying } from '../../stores/player.js';
  import { playRows, playAlbum, playingContext, isContext } from '../../library.js';
  import { sized } from '../../imageproxy.js';
  import { recordTypeLabel } from '../../format.js';
  import { SCORES, place, unplace, tierOf, unplaced, updateTier, addTier, removeTier, moveTier, setScore, ratedCount, sharesOneCover } from '../../tierlist/model.js';
  import { tierlistModel, tierlistBlob } from '../../tierlist/render.js';
  import { me } from '../../stores/me.js';
  import PageHead from '../PageHead.svelte';
  import TierTile from './TierTile.svelte';
  import TierEditDialog from './TierEditDialog.svelte';
  import ImageDialog from '../ImageDialog.svelte';
  import Image from '@lucide/svelte/icons/image';
  import Disc3 from '@lucide/svelte/icons/disc-3';
  import Play from '@lucide/svelte/icons/play';
  import Pause from '@lucide/svelte/icons/pause';
  import Pencil from '@lucide/svelte/icons/pencil';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import Plus from '@lucide/svelte/icons/plus';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import X from '@lucide/svelte/icons/x';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';

  export let draft;

  const dispatch = createEventDispatcher();
  const canDrag = typeof matchMedia === 'function' && matchMedia('(pointer: fine)').matches;

  $: byId = new Map(draft.items.map((item) => [item.id, item]));
  $: pool = draft.system === 'scores' ? [] : unplaced(draft);
  $: rated = ratedCount(draft);
  $: textOnly = sharesOneCover(draft.items);

  $: playingNow = $isPlaying ? $nowPlaying : null;
  $: playingCtx = $isPlaying ? $playingContext : null;
  const isCurrent = (item, current, ctx) => (item.kind === 'release' ? isContext(ctx, 'album', item.id) : !!current && String(current.deezerId) === item.id);

  function play(item) {
    if (isCurrent(item, $nowPlaying, $playingContext)) {
      player.toggle();
      return;
    }
    if (item.kind === 'release') {
      playAlbum(item.id).catch((e) => toast(e.message, 'error'));
      return;
    }
    playRows(draft.items, draft.items.indexOf(item));
  }

  $: showYear = draft.source?.kind !== 'album';
  $: subtitle = (item) => [item.kind === 'release' ? recordTypeLabel(item.recordType, $lang) : item.artist, showYear && item.year].filter(Boolean).join(' • ');
  const header = (item) => ({ title: item.title, subtitle: subtitle(item), image: item.coverUrl || null });

  function itemMenu(e, item) {
    const current = tierOf(draft, item.id);
    openMenu(
      e,
      [
        ...draft.tiers.map((tier) => ({ label: tier.label, checked: current?.id === tier.id, onClick: () => (draft = place(draft, item.id, tier.id)) })),
        ...(current ? [{ separator: true }, { label: $t('tier.removeFromTier'), icon: X, onClick: () => (draft = unplace(draft, item.id)) }] : []),
      ],
      header(item),
    );
  }

  let editing = null;
  let picture = null;

  function tierMenu(e, tier, i) {
    openMenu(
      e,
      [
        { label: $t('tier.editTier'), icon: Pencil, onClick: () => (editing = tier) },
        ...(i > 0 ? [{ label: $t('tier.moveUp'), icon: ArrowUp, onClick: () => (draft = moveTier(draft, tier.id, -1)) }] : []),
        ...(i < draft.tiers.length - 1 ? [{ label: $t('tier.moveDown'), icon: ArrowDown, onClick: () => (draft = moveTier(draft, tier.id, 1)) }] : []),
        { separator: true },
        { label: $t('tier.addAbove'), icon: Plus, onClick: () => (draft = addTier(draft, tier.id, false)) },
        { label: $t('tier.addBelow'), icon: Plus, onClick: () => (draft = addTier(draft, tier.id, true)) },
        ...(draft.tiers.length > 1 ? [{ separator: true }, { label: $t('tier.deleteTier'), icon: Trash2, danger: true, onClick: () => (draft = removeTier(draft, tier.id)) }] : []),
      ],
      { title: tier.label },
    );
  }

  function saveTier(e) {
    draft = updateTier(draft, editing.id, e.detail);
    editing = null;
  }

  function scoreMenu(e, item) {
    const score = draft.scores[item.id];
    openMenu(
      e,
      [
        ...SCORES.map((n) => ({ label: String(n), checked: score === n, onClick: () => (draft = setScore(draft, item.id, n)) })),
        ...(score ? [{ separator: true }, { label: $t('tier.resetScore'), icon: X, onClick: () => (draft = setScore(draft, item.id, null)) }] : []),
      ],
      header(item),
    );
  }

  let dragId = null;
  let over = null;
  const POOL = 'pool';

  function dragStart(e, id) {
    dragId = id;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', id);
  }
  function dragEnd() {
    dragId = null;
    over = null;
  }
  function allow(e, target) {
    if (!dragId) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    over = target;
  }
  function leave(e, target) {
    if (over === target && !e.currentTarget.contains(e.relatedTarget)) over = null;
  }
  function drop(e, target, beforeId = null) {
    if (!dragId) return;
    e.preventDefault();
    e.stopPropagation();
    if (beforeId !== dragId) draft = target === POOL ? unplace(draft, dragId) : place(draft, dragId, target, beforeId);
    dragEnd();
  }
</script>

<PageHead title={draft.title} intro={rated === draft.items.length ? $t('tier.allRated') : $t('tier.rated', { n: rated, total: draft.items.length })}>
  <button class="pill primary" disabled={!rated} on:click={() => (picture = tierlistBlob(tierlistModel(draft, { username: $me?.username, lang: $lang })))}>
    <Image size={16} /> {$t('tier.picture')}
  </button>
  <button class="pill" on:click={() => dispatch('restart')}><RotateCcw size={16} /> {$t('tier.restart')}</button>
</PageHead>

{#if draft.system === 'scores'}
  <ul class="scores">
    {#each draft.items as item (item.id)}
      <li class="score-row">
        <button class="cover" class:playing={isCurrent(item, playingNow, playingCtx)} aria-label={$t(isCurrent(item, playingNow, playingCtx) ? 'player.pause' : 'player.play')} on:click={() => play(item)}>
          {#if item.coverUrl}<img src={sized(item.coverUrl, 120)} alt="" loading="lazy" />{:else}<Disc3 size={20} />{/if}
          <span class="overlay">{#if isCurrent(item, playingNow, playingCtx)}<Pause size={18} fill="currentColor" />{:else}<Play size={18} fill="currentColor" />{/if}</span>
        </button>
        <span class="text">
          <span class="title">{item.title}</span>
          {#if subtitle(item)}<span class="sub">{subtitle(item)}</span>{/if}
        </span>
        <button class="pill score" class:active={!!draft.scores[item.id]} aria-haspopup="menu" aria-label={$t('tier.score')} on:click={(e) => scoreMenu(e, item)}>
          {draft.scores[item.id] || $t('tier.noScore')}
        </button>
      </li>
    {/each}
  </ul>
{:else}
  <div class="board" role="list">
    {#each draft.tiers as tier, i (tier.id)}
      <div class="tier" class:over={over === tier.id} role="listitem" on:dragover={(e) => allow(e, tier.id)} on:dragleave={(e) => leave(e, tier.id)} on:drop={(e) => drop(e, tier.id)}>
        <button class="label" class:long={tier.label.length > 3} style:background={tier.color} aria-haspopup="menu" on:click={(e) => tierMenu(e, tier, i)}>{tier.label}</button>
        <div class="row" role="list">
          {#each tier.items as id (id)}
            {@const item = byId.get(id)}
            {#if item}
              <TierTile
                {item}
                {textOnly}
                draggable={canDrag}
                dragging={dragId === id}
                playing={isCurrent(item, playingNow, playingCtx)}
                on:open={(e) => itemMenu(e.detail, item)}
                on:play={() => play(item)}
                on:dragstart={(e) => dragStart(e, id)}
                on:dragend={dragEnd}
                on:drop={(e) => drop(e, tier.id, id)}
              />
            {/if}
          {/each}
        </div>
      </div>
    {/each}
  </div>

  {#if pool.length}
    <section class="pool" class:over={over === POOL} on:dragover={(e) => allow(e, POOL)} on:dragleave={(e) => leave(e, POOL)} on:drop={(e) => drop(e, POOL)} aria-label={$t('tier.unrated')}>
      <h2>{$t('tier.unrated')} <span class="muted">{pool.length}</span></h2>
      <div class="row" role="list">
        {#each pool as item (item.id)}
          <TierTile
            {item}
            {textOnly}
            draggable={canDrag}
            dragging={dragId === item.id}
            playing={isCurrent(item, playingNow, playingCtx)}
            on:open={(e) => itemMenu(e.detail, item)}
            on:play={() => play(item)}
            on:dragstart={(e) => dragStart(e, item.id)}
            on:dragend={dragEnd}
          />
        {/each}
      </div>
    </section>
  {/if}
{/if}

{#if picture}
  <ImageDialog title={$t('tier.picture')} image={picture} fileName="kaikku-tierlist.png" on:close={() => (picture = null)} />
{/if}

{#if editing}
  <TierEditDialog tier={editing} on:save={saveTier} on:close={() => (editing = null)} />
{/if}

<style>
  .board {
    display: flex;
    flex-direction: column;
    gap: 2px;
    border-radius: var(--radius-md);
    overflow: hidden;
    background: #000;
  }
  .tier {
    display: flex;
    min-height: 96px;
    background: var(--bg-card);
    transition: background-color 0.15s;
  }
  .tier.over {
    background: var(--bg-hover);
  }
  .pool.over {
    background: var(--bg-press);
  }
  .label {
    width: 88px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 6px;
    color: #121212;
    font-family: var(--font-display);
    font-size: 26px;
    font-weight: 800;
    line-height: 1.1;
    text-align: center;
    overflow-wrap: break-word;
    hyphens: auto;
  }
  .label.long {
    font-size: 14px;
  }
  @media (hover: hover) {
    .label:hover {
      filter: brightness(1.08);
    }
  }
  .row {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-content: flex-start;
    gap: 10px;
    padding: 10px;
  }
  .pool {
    position: sticky;
    bottom: 0;
    z-index: 2;
    margin: 24px -8px 0;
    padding: 12px 8px 8px;
    border-radius: var(--radius-md) var(--radius-md) 0 0;
    background: var(--surface);
    box-shadow: 0 -8px 24px rgba(0, 0, 0, 0.45);
    transition: background-color 0.15s;
  }
  .pool h2 {
    display: flex;
    gap: 8px;
    font-size: 16px;
  }
  .pool .row {
    max-height: min(290px, 38vh);
    overflow-y: auto;
    padding: 10px 0 4px;
  }
  .scores {
    list-style: none;
    margin: 0;
    padding: 0;
    max-width: 720px;
  }
  .score-row {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
  }
  @media (hover: hover) {
    .score-row:hover {
      background: var(--bg-hover);
    }
  }
  .cover {
    position: relative;
    width: 48px;
    height: 48px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 4px;
    overflow: hidden;
    background: var(--bg-card);
    color: var(--text-dim);
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .overlay {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: rgba(0, 0, 0, 0.5);
    color: #fff;
    opacity: 0;
    transition: opacity 0.15s;
  }
  .cover.playing .overlay,
  .cover:focus-visible .overlay {
    opacity: 1;
  }
  @media (hover: hover) {
    .score-row:hover .overlay {
      opacity: 1;
    }
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title,
  .sub {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    font-size: 15px;
  }
  .sub {
    font-size: 13px;
    color: var(--text-dim);
  }
  .score {
    min-width: 72px;
    justify-content: center;
  }
  .score.active {
    font-weight: 800;
    font-variant-numeric: tabular-nums;
  }
  @media (max-width: 768px) {
    .tier {
      min-height: 80px;
    }
    .label {
      width: 56px;
      font-size: 22px;
    }
    .label.long {
      font-size: 11px;
    }
    .row {
      gap: 8px;
      padding: 8px;
    }
    .pool {
      bottom: calc(var(--tabbar-h) + env(safe-area-inset-bottom));
    }
    :global(.shell.with-player) .pool {
      bottom: calc(var(--tabbar-h) + 72px + env(safe-area-inset-bottom));
    }
  }
</style>
