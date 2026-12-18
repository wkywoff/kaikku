<script>
  import { createEventDispatcher, tick } from 'svelte';
  import { api } from '../api.js';
  import { t } from '../i18n.js';
  import { toast } from '../stores/toast.js';
  import { httpLink, imageFromTransfer, isTextField, readClipboard, linkErrorKey } from '../imageSource.js';
  import Link2 from '@lucide/svelte/icons/link-2';
  import ClipboardPaste from '@lucide/svelte/icons/clipboard-paste';
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';

  export let disabled = false;
  export let align = 'center';
  export let catchPaste = true;

  const dispatch = createEventDispatcher();
  let root;
  let fileInput;
  let linkInput;
  let linkOpen = false;
  let link = '';
  let loading = false;

  export function choose() {
    if (!disabled) fileInput.click();
  }

  function emit(blob) {
    if (blob && blob.type.startsWith('image/')) dispatch('image', blob);
    else toast($t('edit.badImage'), 'error');
  }

  async function openLink() {
    linkOpen = !linkOpen;
    if (!linkOpen) return;
    await tick();
    linkInput?.focus();
  }

  async function fetchLink(value) {
    const url = httpLink(value);
    if (!url) {
      toast($t('image.badLink'), 'error');
      return;
    }
    loading = true;
    try {
      emit(await api.imageFromLink(url));
      link = '';
      linkOpen = false;
    } catch (err) {
      toast($t(linkErrorKey(err)), 'error');
    } finally {
      loading = false;
    }
  }

  async function pasteFromClipboard() {
    const got = await readClipboard(navigator.clipboard);
    if (got.image) emit(got.image);
    else if (got.link) fetchLink(got.link);
    else if (got.empty) toast($t('image.clipboardEmpty'));
    else toast($t('image.clipboardUnsupported'));
  }

  function inTopLayer() {
    const modals = document.querySelectorAll('[aria-modal="true"]');
    const top = modals[modals.length - 1];
    return !top || top.contains(root);
  }

  function onPaste(e) {
    if (!catchPaste || disabled || loading || !root || !inTopLayer()) return;
    const file = imageFromTransfer(e.clipboardData);
    if (file) {
      e.preventDefault();
      emit(file);
      return;
    }
    if (isTextField(e.target)) return;
    const url = httpLink(e.clipboardData?.getData('text/plain'));
    if (url) {
      e.preventDefault();
      fetchLink(url);
    }
  }

  function onLinkKey(e) {
    if (e.key === 'Enter') {
      e.preventDefault();
      fetchLink(link);
    } else if (e.key === 'Escape') {
      e.stopPropagation();
      linkOpen = false;
    }
  }
</script>

<svelte:window on:paste={onPaste} />

<div class="image-source" bind:this={root}>
  <div class="actions" class:start={align === 'start'}>
    <button type="button" class="text-btn" class:on={linkOpen} disabled={disabled || loading} on:click={openLink} aria-expanded={linkOpen}>
      <Link2 size={16} />{$t('image.byLink')}
    </button>
    <button type="button" class="text-btn" disabled={disabled || loading} on:click={pasteFromClipboard} title={$t('image.pasteHint')}>
      <ClipboardPaste size={16} />{$t('image.paste')}
    </button>
  </div>
  {#if linkOpen}
    <div class="link-row">
      <input
        bind:this={linkInput}
        bind:value={link}
        class="input"
        type="url"
        inputmode="url"
        placeholder="https://…"
        aria-label={$t('image.linkLabel')}
        readonly={loading}
        on:keydown={onLinkKey}
      />
      <button type="button" class="pill outline lg go" disabled={loading || !link.trim()} on:click={() => fetchLink(link)} aria-label={$t('image.load')}>
        {#if loading}<LoaderCircle class="spin" size={16} />{:else}<ArrowRight size={16} />{/if}
      </button>
    </div>
  {:else if loading}
    <div class="loading"><LoaderCircle class="spin" size={16} /></div>
  {/if}
</div>
<input bind:this={fileInput} type="file" accept="image/*" hidden on:change={(e) => (emit(e.currentTarget.files?.[0]), (e.currentTarget.value = ''))} />

<style>
  .image-source {
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 100%;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 4px 14px;
  }
  .actions.start {
    justify-content: flex-start;
  }
  .actions .text-btn.on {
    color: var(--text);
  }
  .link-row {
    display: flex;
    gap: 8px;
  }
  .link-row .input {
    flex: 1;
  }
  .go {
    flex-shrink: 0;
    width: 40px;
    padding: 0;
    justify-content: center;
  }
  .loading {
    display: flex;
    justify-content: center;
    color: var(--text-dim);
  }
</style>
