<script>
  import { createEventDispatcher } from 'svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { t } from '../../i18n.js';

  export let id;
  export let icon;
  export let label;
  export let hint = '';
  export let placeholder = '';
  export let value = '';
  export let error = '';
  export let busy = false;
  export let url = false;

  const dispatch = createEventDispatcher();
  const submit = () => value.trim() && !busy && dispatch('submit');
</script>

<div class="field link-field">
  <label class="label sub" for={id}><svelte:component this={icon} size={16} /> {label}</label>
  <div class="link-row">
    <input class="input" {id} type="text" inputmode={url ? 'url' : null} bind:value {placeholder} on:keydown={(e) => e.key === 'Enter' && (e.preventDefault(), submit())} />
    <button type="button" class="pill outline lg" disabled={!value.trim() || busy} on:click={submit}>
      {#if busy}<LoaderCircle class="spin" size={16} />{/if}{$t('upload.add')}
    </button>
  </div>
  {#if error}<p class="error-text">{error}</p>{/if}
  {#if hint}<small>{hint}</small>{/if}
</div>

<style>
  .link-field {
    padding-top: 20px;
    border-top: 1px solid var(--border);
  }
  .error-text {
    margin: 0;
  }
</style>
