<script>
  import { sized } from '../../imageproxy.js';
  import UserRound from '@lucide/svelte/icons/user-round';
  import Disc3 from '@lucide/svelte/icons/disc-3';

  export let name;
  export let image = null;
  export let round = false;
</script>

<div class="chosen">
  <span class="pic" class:round>
    {#if image}<img src={sized(image, 200)} alt="" />{:else if round}<UserRound size={28} />{:else}<Disc3 size={28} />{/if}
  </span>
  <div class="text">
    <div class="name">{name}</div>
    <slot />
  </div>
</div>

<style>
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
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-card);
    color: var(--text-dim);
  }
  .pic.round {
    border-radius: 50%;
  }
  .pic img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .text {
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
</style>
