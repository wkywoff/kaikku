<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n.js';
  import { TIER_COLORS } from '../../tierlist/model.js';
  import Dialog from '../Dialog.svelte';
  import Check from '@lucide/svelte/icons/check';

  export let tier;

  const dispatch = createEventDispatcher();
  let label = tier.label;
  let color = tier.color;

  function save() {
    if (!label.trim()) return;
    dispatch('save', { label: label.trim(), color });
  }
</script>

<Dialog title={$t('tier.editTier')} width={400} onSubmit={save} on:close>
  <label class="field">
    <span>{$t('tier.label')}</span>
    <!-- svelte-ignore a11y_autofocus -->
    <input class="input" type="text" bind:value={label} maxlength="40" required autofocus />
  </label>
  <div class="field">
    <span>{$t('tier.color')}</span>
    <div class="swatches" role="radiogroup" aria-label={$t('tier.color')}>
      {#each TIER_COLORS as c (c)}
        <button type="button" class="swatch" role="radio" aria-checked={c === color} aria-label={c} style:background={c} on:click={() => (color = c)}>
          {#if c === color}<Check size={18} />{/if}
        </button>
      {/each}
    </div>
  </div>

  <svelte:fragment slot="footer">
    <span class="preview" style:background={color}>{label.trim() || '?'}</span>
    <button type="submit" class="pill primary lg" disabled={!label.trim()}>{$t('edit.save')}</button>
  </svelte:fragment>
</Dialog>

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .field > span {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .swatches {
    display: grid;
    grid-template-columns: repeat(6, 1fr);
    gap: 8px;
  }
  .swatch {
    aspect-ratio: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 8px;
    color: #121212;
  }
  .swatch[aria-checked='true'] {
    box-shadow: 0 0 0 2px var(--surface), 0 0 0 4px var(--text);
  }
  .preview {
    min-width: 48px;
    max-width: 50%;
    padding: 8px 12px;
    border-radius: 6px;
    color: #121212;
    font-family: var(--font-display);
    font-weight: 800;
    text-align: center;
    overflow-wrap: anywhere;
  }
</style>
