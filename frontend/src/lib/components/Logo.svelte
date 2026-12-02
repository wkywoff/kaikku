<script>
  import { newYear } from '../stores/newYear.js';

  export let size = 32;

  const HAT_RED = '#B3122E';
  const HAT_FUR = '#F4F1EA';
</script>

<svg viewBox="0 0 100 100" width={size} height={size} overflow="visible" aria-hidden="true">
  <path d="M30 0 H70 C88 0 100 12 100 30 V70 C100 88 88 100 70 100 H30 C12 100 0 88 0 70 V30 C0 12 12 0 30 0 Z" fill="#FF4D2E" />
  <path d="M30 22 V78 M34 50 C45.3 51.9 51.9 47.2 54 36 C56.1 24.8 62.7 20.1 74 22 M34 50 C45.3 48.1 51.9 52.8 54 64 C56.1 75.2 62.7 79.9 74 78" fill="none" stroke="#141414" stroke-width="11" stroke-linecap="round" stroke-linejoin="round" />
  {#if $newYear}
    <g transform="translate(64 1) rotate(10)">
      <path d="M-22 0 C-20 -18 -12 -34 0 -42 C14 -51 32 -48 40 -32 C43 -26 44 -18 43 -12 C38 -22 26 -30 12 -28 C16 -16 20 -8 22 0 Z" fill={HAT_RED} stroke={HAT_RED} stroke-width="5" stroke-linejoin="round" />
      <rect x="-28" y="-7" width="56" height="14" rx="7" fill={HAT_FUR} />
      <circle cx="43" cy="-12" r="7" fill={HAT_FUR} />
    </g>
  {/if}
</svg>

<style>
  svg {
    display: block;
    flex-shrink: 0;
  }
</style>
