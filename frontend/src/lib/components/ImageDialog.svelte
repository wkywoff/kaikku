<script>
  import { onDestroy } from 'svelte';
  import { t } from '../i18n.js';
  import { toast } from '../stores/toast.js';
  import Dialog from './Dialog.svelte';
  import Copy from '@lucide/svelte/icons/copy';
  import Download from '@lucide/svelte/icons/download';
  import Share2 from '@lucide/svelte/icons/share-2';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';

  export let title;
  export let image;
  export let fileName;
  export let ratio = '';

  let file = null;
  let url = '';
  let error = '';

  $: wait(image, fileName);
  let seq = 0;
  async function wait(pending, name) {
    const my = ++seq;
    error = '';
    try {
      const blob = await pending;
      if (my !== seq) return;
      if (url) URL.revokeObjectURL(url);
      file = new File([blob], name, { type: 'image/png' });
      url = URL.createObjectURL(file);
    } catch {
      if (my === seq) error = $t('image.failed');
    }
  }
  onDestroy(() => url && URL.revokeObjectURL(url));

  $: canShare = !!file && typeof navigator !== 'undefined' && !!navigator.canShare?.({ files: [file] });
  const canCopy = typeof ClipboardItem === 'function' && typeof navigator !== 'undefined' && !!navigator.clipboard?.write;

  function download() {
    const a = document.createElement('a');
    a.href = url;
    a.download = file.name;
    a.click();
  }

  async function copy() {
    try {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': file })]);
      toast($t('image.copied'));
    } catch {
      toast($t('image.copyFailed'), 'error');
    }
  }

  async function share() {
    try {
      await navigator.share({ files: [file] });
    } catch (e) {
      if (e?.name !== 'AbortError') download();
    }
  }
</script>

<Dialog {title} width={400} on:close>
  <div class="preview" class:fixed={!!ratio} style:aspect-ratio={ratio || null} aria-busy={!url && !error}>
    {#if url}
      <img src={url} alt={title} />
    {:else if error}
      <p class="error-text">{error}</p>
    {:else}
      <span class="spin"><LoaderCircle size={28} /></span>
    {/if}
  </div>

  <svelte:fragment slot="footer">
    <div class="buttons">
      {#if canCopy}
        <button type="button" class="pill lg" on:click={copy} disabled={!url}><Copy size={16} /> {$t('image.copy')}</button>
      {/if}
      {#if canShare}
        <button type="button" class="pill lg" on:click={download} disabled={!url}><Download size={16} /> {$t('image.download')}</button>
        <button type="button" class="pill primary lg" on:click={share}><Share2 size={16} /> {$t('share.share')}</button>
      {:else}
        <button type="button" class="pill primary lg" on:click={download} disabled={!url}><Download size={16} /> {$t('image.download')}</button>
      {/if}
    </div>
  </svelte:fragment>
</Dialog>

<style>
  .preview {
    display: flex;
    align-items: center;
    justify-content: center;
    flex: 0 0 auto;
    min-width: min(240px, 100%);
    min-height: 200px;
    max-height: min(560px, 100dvh - 190px);
    border-radius: 14px;
    overflow: hidden;
    background: #121212;
  }
  .preview.fixed {
    align-self: center;
    height: min(560px, 100dvh - 190px, (100vw - 80px) * 16 / 9);
  }
  .preview:not(.fixed) {
    overflow-y: auto;
    align-items: flex-start;
  }
  .preview img {
    width: 100%;
    display: block;
  }
  .preview.fixed img {
    height: 100%;
    object-fit: contain;
  }
  .preview .spin {
    display: flex;
    align-self: center;
    color: var(--text-dim);
  }
  .buttons {
    flex: 1;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .buttons > :global(*) {
    flex: 1 1 auto;
    justify-content: center;
  }
</style>
