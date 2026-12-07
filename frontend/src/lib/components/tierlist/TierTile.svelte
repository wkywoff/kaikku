<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n.js';
  import { sized } from '../../imageproxy.js';
  import Disc3 from '@lucide/svelte/icons/disc-3';
  import Play from '@lucide/svelte/icons/play';
  import Pause from '@lucide/svelte/icons/pause';

  export let item;
  export let textOnly = false;
  export let playing = false;
  export let draggable = false;
  export let dragging = false;

  const dispatch = createEventDispatcher();
</script>

<div class="tile" class:text-only={textOnly} class:dragging class:playing draggable={draggable ? 'true' : undefined} on:dragstart on:dragend on:drop role="listitem">
  <button type="button" class="face" title={item.title} aria-haspopup="menu" on:click={(e) => dispatch('open', e)}>
    {#if !textOnly}
      <span class="art">
        {#if item.coverUrl}<img src={sized(item.coverUrl, 200)} alt="" loading="lazy" draggable="false" />{:else}<Disc3 size={28} />{/if}
      </span>
    {/if}
    <span class="name">{item.title}</span>
  </button>
  <button type="button" class="play" aria-label={$t(playing ? 'player.pause' : 'player.play')} title={$t(playing ? 'player.pause' : 'player.play')} on:click={() => dispatch('play')}>
    {#if playing}<Pause size={14} fill="currentColor" />{:else}<Play size={14} fill="currentColor" />{/if}
  </button>
</div>

<style>
  .tile {
    --tile: 88px;
    position: relative;
    width: var(--tile);
    flex-shrink: 0;
  }
  .tile.dragging {
    opacity: 0.35;
  }
  .tile[draggable='true'] {
    cursor: grab;
  }
  .face {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 4px;
    text-align: left;
    border-radius: 6px;
  }
  .art {
    width: var(--tile);
    height: var(--tile);
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 6px;
    overflow: hidden;
    background: var(--bg-card);
    color: var(--text-dim);
  }
  .art img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .name {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
    font-size: 12px;
    line-height: 1.25;
    color: var(--text);
  }
  .text-only {
    --tile: 132px;
  }
  .text-only .face {
    min-height: 60px;
    justify-content: center;
    padding: 8px 30px 8px 10px;
    background: rgba(255, 255, 255, 0.08);
  }
  .text-only .name {
    -webkit-line-clamp: 3;
    line-clamp: 3;
    font-size: 13px;
  }
  .play {
    position: absolute;
    top: calc(var(--tile) - 34px);
    right: 6px;
    width: 28px;
    height: 28px;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.4);
    opacity: 0;
    transition:
      opacity 0.15s,
      transform 0.1s;
  }
  .text-only .play {
    top: 6px;
    right: 6px;
    width: 22px;
    height: 22px;
  }
  .tile.playing .play,
  .play:focus-visible {
    opacity: 1;
  }
  .play:active {
    transform: scale(0.92);
  }
  @media (hover: hover) {
    .tile:hover .play {
      opacity: 1;
    }
  }
  @media (hover: none) {
    .play {
      opacity: 1;
    }
  }
  @media (max-width: 768px) {
    .tile {
      --tile: 72px;
    }
    .text-only {
      --tile: 120px;
    }
  }
</style>
