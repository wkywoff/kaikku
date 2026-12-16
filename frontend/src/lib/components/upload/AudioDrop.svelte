<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n.js';
  import { AUDIO_ACCEPT, isAudioFile, naturalCompare } from '../../uploads.js';
  import Upload from '@lucide/svelte/icons/upload';

  export let hint = '';
  export let invalid = false;

  const dispatch = createEventDispatcher();
  let fileInput;
  let over = false;

  function pick(list) {
    const files = [...list].filter(isAudioFile).sort((a, b) => naturalCompare(a.name, b.name));
    if (files.length) dispatch('files', files);
    else if (list.length) dispatch('rejected');
  }
  function onDrop(e) {
    over = false;
    pick(e.dataTransfer?.files || []);
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="drop"
  class:over
  class:invalid
  on:dragover|preventDefault={() => (over = true)}
  on:dragleave={() => (over = false)}
  on:drop|preventDefault={onDrop}
>
  <Upload size={28} />
  <div class="drop-text">
    <strong>{$t('upload.dropAudio')}</strong>
    <span>{hint || $t('upload.audioHint')}</span>
  </div>
  <button type="button" class="pill outline lg" on:click={() => fileInput.click()}>{$t('upload.chooseFiles')}</button>
  <input bind:this={fileInput} type="file" accept={AUDIO_ACCEPT} multiple hidden on:change={(e) => (pick(e.currentTarget.files), (e.currentTarget.value = ''))} />
</div>

<style>
  .drop {
    display: flex;
    align-items: center;
    gap: 16px;
    padding: 20px;
    border: 2px dashed var(--line);
    border-radius: 8px;
    color: var(--text-dim);
    transition:
      border-color 0.15s,
      background-color 0.15s;
  }
  .drop.over {
    border-color: var(--text);
    background: rgba(255, 255, 255, 0.04);
  }
  .drop.invalid {
    border-color: var(--danger);
  }
  .drop-text {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .drop-text strong {
    color: var(--text);
    font-size: 15px;
  }
  .drop-text span {
    font-size: 13px;
  }
  @media (max-width: 560px) {
    .drop {
      flex-direction: column;
      align-items: flex-start;
    }
  }
</style>
