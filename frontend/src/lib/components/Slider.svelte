<script>
  import { createEventDispatcher } from 'svelte';
  import { ratioAt } from '../sliderRatio.js';

  export let value = 0;
  export let max = 1;
  export let step = 0.01;
  export let label = '';
  export let formatPeek = null;
  export let exact = null;

  const dispatch = createEventDispatcher();
  let dragging = false;
  let dragValue = 0;
  let inside = false;
  let hovered = null;

  $: shown = dragging ? dragValue : value;
  $: pct = max > 0 ? Math.min(100, Math.max(0, (shown / max) * 100)) : 0;
  $: peeking = formatPeek && max > 0 && hovered !== null && (inside || dragging);
  $: peek = dragging ? dragValue / max : hovered;

  function onPointerEnter(e) {
    inside = true;
    hovered = null;
    onPointerMove(e);
  }
  function onPointerMove(e) {
    if (!formatPeek || e.pointerType === 'touch') return;
    const box = e.currentTarget.getBoundingClientRect();
    hovered = ratioAt(e.clientX - box.left, box.width);
  }
  function onKeyDown(e) {
    if (exact && !dragging) e.currentTarget.value = exact();
  }
  function onInput(e) {
    dragging = true;
    dragValue = Number(e.target.value);
    dispatch('input', dragValue);
  }
  function onChange(e) {
    dispatch('change', dragging ? dragValue : Number(e.target.value));
    dragging = false;
    if (matchMedia('(hover: none)').matches) e.target.blur();
  }
</script>

<span class="wrap" style="--pct: {pct}%; --peek: {peeking ? peek * 100 : 0}%">
  <input
    class="slider"
    type="range"
    min="0"
    {max}
    {step}
    value={shown}
    aria-label={label}
    on:keydown={onKeyDown}
    on:input={onInput}
    on:change={onChange}
    on:pointerenter={onPointerEnter}
    on:pointermove={onPointerMove}
    on:pointerleave={() => (inside = false)}
    on:pointercancel={() => (dragging = false)}
  />
  {#if peeking}
    <span class="peek num" aria-hidden="true">{formatPeek(peek * max)}</span>
  {/if}
</span>

<style>
  .wrap {
    --rest: rgba(255, 255, 255, 0.3);
    --ahead: rgba(255, 255, 255, 0.7);
    position: relative;
    display: flex;
    width: 100%;
    min-width: 0;
  }
  .peek {
    position: absolute;
    bottom: calc(100% + 6px);
    left: clamp(16px, var(--peek), 100% - 16px);
    z-index: 20;
    padding: 4px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-press);
    color: var(--text);
    font-size: 14px;
    line-height: 1.3;
    white-space: nowrap;
    pointer-events: none;
    transform: translateX(-50%);
  }
  .slider {
    -webkit-appearance: none;
    appearance: none;
    width: 100%;
    height: 12px;
    margin: 0;
    background: transparent;
    cursor: pointer;
    --fill: #fff;
  }
  @media (hover: hover) {
    .slider:hover,
    .slider:focus-visible {
      --fill: var(--player-accent, var(--accent));
    }
  }
  .slider::-webkit-slider-runnable-track {
    height: 4px;
    border-radius: 2px;
    background: linear-gradient(to right, var(--fill) var(--pct), var(--ahead) var(--pct), var(--ahead) max(var(--pct), var(--peek)), var(--rest) max(var(--pct), var(--peek)));
  }
  .slider::-moz-range-track {
    height: 4px;
    border-radius: 2px;
    background: linear-gradient(to right, var(--ahead) var(--peek), var(--rest) var(--peek));
  }
  .slider::-moz-range-progress {
    height: 4px;
    border-radius: 2px;
    background: var(--fill);
  }
  .slider::-webkit-slider-thumb {
    -webkit-appearance: none;
    width: 12px;
    height: 12px;
    margin-top: -4px;
    border-radius: 50%;
    background: #fff;
    border: none;
    opacity: 0;
    box-shadow: 0 2px 4px rgba(0, 0, 0, 0.5);
  }
  .slider::-moz-range-thumb {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: #fff;
    border: none;
    opacity: 0;
  }
  .slider:focus-visible::-webkit-slider-thumb,
  .slider:active::-webkit-slider-thumb {
    opacity: 1;
  }
  @media (hover: hover) {
    .slider:hover::-webkit-slider-thumb {
      opacity: 1;
    }
  }
  .slider:active::-moz-range-thumb {
    opacity: 1;
  }
  @media (hover: hover) {
    .slider:hover::-moz-range-thumb {
      opacity: 1;
    }
  }
  .slider:focus-visible {
    outline: none;
  }
  @media (hover: none) {
    .slider::-webkit-slider-thumb {
      opacity: 1;
    }
  }
</style>
