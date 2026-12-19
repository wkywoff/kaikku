<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../i18n.js';
  import { AUDIO_ACCEPT, MAX_AUDIO_BYTES } from '../uploads.js';
  import { toast } from '../stores/toast.js';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import FileMusic from '@lucide/svelte/icons/file-music';
  import Download from '@lucide/svelte/icons/download';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';
  import SquarePlay from '@lucide/svelte/icons/square-play';
  import AudioLines from '@lucide/svelte/icons/audio-lines';

  export let kind = 'catalog';
  export let state = '';
  export let busy = '';
  export let progress = null;
  export let canRedownload = false;
  export let canRetry = false;
  export let link;
  export let id = 'sound';

  const dispatch = createEventDispatcher();
  let fileInput;

  const VIDEO_HINTS = { catalog: 'sound.videoCatalog', own: 'sound.videoOwn', missing: 'sound.videoMissing' };
  const STATES = { stored: 'ok', uploaded: 'ok', waiting: '', missing: 'bad' };

  function picked(e) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!file) return;
    if (file.size > MAX_AUDIO_BYTES) return toast($t('edit.audioTooBig'), 'error');
    dispatch('file', file);
  }

  function useVideo() {
    const text = (link || '').trim();
    if (text && !busy) dispatch('video', text);
  }
</script>

<div class="sound">
  <div class="head">
    <AudioLines size={16} />
    <span class="caption">{$t('sound.title')}</span>
    {#if state}<span class="state {STATES[state] || ''}">{$t(`sound.${state}`)}</span>{/if}
  </div>

  <div class="buttons">
    <button type="button" class="pill outline lg" disabled={!!busy} on:click={() => fileInput.click()}>
      {#if busy === 'file'}
        <LoaderCircle class="spin" size={16} />
        {progress === null || progress < 1 ? $t('edit.uploading', { pct: Math.floor((progress || 0) * 100) }) : $t('edit.preparing')}
      {:else}
        <FileMusic size={16} /> {$t(kind === 'own' ? 'sound.replaceFile' : 'sound.uploadFile')}
      {/if}
    </button>
    <input bind:this={fileInput} type="file" accept={AUDIO_ACCEPT} hidden on:change={picked} />
    {#if canRedownload}
      <button type="button" class="pill outline lg" disabled={!!busy} on:click={() => dispatch('redownload')}>
        {#if busy === 'redownload'}<LoaderCircle class="spin" size={16} />{:else}<Download size={16} />{/if}
        {$t('sound.redownload')}
      </button>
    {/if}
    {#if canRetry}
      <button type="button" class="pill outline lg" disabled={!!busy} on:click={() => dispatch('retry')}>
        {#if busy === 'retry'}<LoaderCircle class="spin" size={16} />{:else}<RotateCw size={16} />{/if}
        {$t('missing.retry')}
      </button>
    {/if}
  </div>
  <small>{$t('sound.formats')}{kind === 'catalog' ? ` ${$t('sound.fileReplaces')}` : ''}</small>

  <label class="sub" for="{id}-video"><SquarePlay size={16} /> {$t('sound.fromVideo')}</label>
  <div class="link-row">
    <input class="input" id="{id}-video" type="text" inputmode="url" bind:value={link} placeholder={$t('upload.youtubeVideoPlaceholder')}
      on:keydown={(e) => e.key === 'Enter' && (e.preventDefault(), useVideo())} />
    <button type="button" class="pill outline lg" disabled={!(link || '').trim() || !!busy} on:click={useVideo}>
      {#if busy === 'video'}<LoaderCircle class="spin" size={16} />{/if}{$t('sound.take')}
    </button>
  </div>
  <small>{$t(VIDEO_HINTS[kind])}</small>
</div>

<style>
  .sound {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text-dim);
  }
  .caption {
    font-size: 14px;
    font-weight: 600;
    color: var(--text);
  }
  .state {
    padding: 2px 8px;
    border-radius: 999px;
    font-size: 12px;
    font-weight: 600;
    background: var(--raised-hover);
    color: var(--text-dim);
  }
  .state.ok {
    color: var(--ok);
  }
  .state.bad {
    color: var(--danger);
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .sub {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    margin-top: 8px;
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .link-row {
    display: flex;
    gap: 8px;
  }
  .link-row .input {
    flex: 1;
    min-width: 0;
  }
  small {
    display: block;
    font-size: 12px;
    line-height: 1.45;
    color: var(--text-faint);
  }
</style>
