<script>
  import { onDestroy, createEventDispatcher } from 'svelte';
  import { api } from '../api.js';
  import { t } from '../i18n.js';
  import { toSquareJpeg } from '../image.js';
  import Artwork from './Artwork.svelte';
  import Dialog from './Dialog.svelte';
  import ImageSource from './ImageSource.svelte';
  import Switch from './Switch.svelte';
  import ImagePlus from '@lucide/svelte/icons/image-plus';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';

  export let playlist;

  const dispatch = createEventDispatcher();
  let title = playlist.title;
  let description = playlist.description || '';
  let isPublic = playlist.is_public;
  let busy = false;
  let error = '';

  let users = [];
  let loadedPeople = false;
  let collab = new Set((playlist.collaborators || []).map((u) => u.id));
  let collabBusy = '';
  api
    .people()
    .then(({ people }) => {
      const friends = people.filter((p) => p.i_follow && p.follows_me);
      const rest = (playlist.collaborators || []).filter((c) => !friends.some((f) => f.id === c.id));
      users = [...friends, ...rest];
    })
    .catch(() => {})
    .finally(() => (loadedPeople = true));
  async function toggleCollaborator(u) {
    collabBusy = u.id;
    error = '';
    try {
      if (collab.has(u.id)) {
        await api.removeCollaborator(playlist.id, u.id);
        collab.delete(u.id);
      } else {
        await api.addCollaborator(playlist.id, u.id);
        collab.add(u.id);
      }
      collab = collab;
      dispatch('collaborators');
    } catch (e) {
      error = e.message;
    } finally {
      collabBusy = '';
    }
  }

  let newImage = null;
  let newImageUrl = null;
  let removeCover = false;
  let imageSource;
  $: hasCustom = !!newImage || (playlist.custom_cover && !removeCover);
  $: previewImages = newImageUrl ? [newImageUrl] : playlist.custom_cover && !removeCover ? playlist.covers : [];

  async function pickImage(file) {
    error = '';
    try {
      newImage = await toSquareJpeg(file);
      if (newImageUrl) URL.revokeObjectURL(newImageUrl);
      newImageUrl = URL.createObjectURL(newImage);
      removeCover = false;
    } catch {
      error = $t('edit.badImage');
    }
  }

  function dropImage() {
    if (newImageUrl) URL.revokeObjectURL(newImageUrl);
    newImage = null;
    newImageUrl = null;
    removeCover = !!playlist.custom_cover;
  }
  onDestroy(() => newImageUrl && URL.revokeObjectURL(newImageUrl));

  async function save() {
    if (!title.trim()) return;
    busy = true;
    error = '';
    try {
      let saved = await api.updatePlaylist(playlist.id, { title, description, is_public: isPublic });
      if (newImage) saved = await api.uploadPlaylistCover(playlist.id, newImage);
      else if (removeCover) saved = await api.deletePlaylistCover(playlist.id);
      dispatch('saved', saved);
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!confirm($t('playlist.deleteConfirm', { name: playlist.title }))) return;
    busy = true;
    try {
      await api.deletePlaylist(playlist.id);
      dispatch('deleted');
    } catch (e) {
      error = e.message;
      busy = false;
    }
  }
</script>

<Dialog title={$t('playlist.edit')} locked={busy} onSubmit={save} on:close>
  <div class="details">
    <div class="cover-col">
      <button type="button" class="cover" on:click={() => imageSource.choose()} disabled={busy} aria-label={$t('playlist.chooseCover')} title={$t('playlist.chooseCover')}>
        {#if previewImages.length}
          <img src={previewImages[0]} alt="" />
        {:else}
          <Artwork images={removeCover ? playlist.mosaic || [] : playlist.covers} iconSize={48} />
        {/if}
        <span class="cover-hover"><ImagePlus size={32} /><span>{$t('playlist.chooseCover')}</span></span>
      </button>
      <ImageSource bind:this={imageSource} disabled={busy} on:image={(e) => pickImage(e.detail)} />
      {#if hasCustom}
        <button type="button" class="text-btn" on:click={dropImage} disabled={busy}>{$t('playlist.removeCover')}</button>
      {/if}
    </div>
    <div class="fields">
      <label>
        <span>{$t('playlist.name')}</span>
        <!-- svelte-ignore a11y_autofocus -->
        <input class="input" type="text" bind:value={title} maxlength="300" required autofocus />
      </label>
      <label>
        <span>{$t('playlist.description')}</span>
        <textarea class="input" bind:value={description} maxlength="1000" rows="4" placeholder={$t('playlist.descriptionPlaceholder')}></textarea>
      </label>
    </div>
  </div>
  <div class="row">
    <div class="label">
      <span>{$t('playlist.public')}</span>
      <small>{$t('playlist.publicHint')}</small>
    </div>
    <Switch checked={isPublic} label={$t('playlist.public')} on:click={() => (isPublic = !isPublic)} />
  </div>

  {#if loadedPeople}
    <div class="collab">
      <div class="label">
        <span>{$t('playlist.collaborators')}</span>
        <small>{$t(users.length ? 'playlist.collaboratorsHint' : 'playlist.noFriends')}</small>
      </div>
      {#each users as u (u.id)}
        <div class="row user">
          <span class="name">{u.username}</span>
          <Switch checked={collab.has(u.id)} label={$t('playlist.collaborator', { name: u.username })} disabled={!!collabBusy} on:click={() => toggleCollaborator(u)} />
        </div>
      {/each}
    </div>
  {/if}

  {#if error}<p class="error-text">{error}</p>{/if}

  <svelte:fragment slot="footer">
    <button type="button" class="text-btn danger" on:click={remove} disabled={busy}><Trash2 size={16} /> {$t('playlist.delete')}</button>
    <button type="submit" class="pill primary lg" disabled={busy || !title.trim()}>
      {#if busy}<LoaderCircle class="spin" size={16} />{/if}
      {$t('edit.save')}
    </button>
  </svelte:fragment>
</Dialog>

<style>
  .collab {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .collab .label {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin-bottom: 4px;
  }
  .collab .label small {
    color: var(--text-dim);
  }
  .user .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .details {
    display: flex;
    gap: 16px;
  }
  .cover-col {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    width: 180px;
    flex-shrink: 0;
  }
  .cover {
    position: relative;
    width: 180px;
    height: 180px;
    flex-shrink: 0;
    border-radius: 4px;
    overflow: hidden;
    background: var(--field);
    box-shadow: 0 4px 60px rgba(0, 0, 0, 0.5);
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .cover-hover {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
    font-size: 14px;
    font-weight: 600;
    background: rgba(0, 0, 0, 0.6);
    opacity: 0;
    transition: opacity 0.15s;
  }
  .cover:focus-visible .cover-hover {
    opacity: 1;
  }
  @media (hover: hover) {
    .cover:hover .cover-hover {
      opacity: 1;
    }
  }
  .fields {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  @media (max-width: 560px) {
    .details {
      flex-direction: column;
      align-items: center;
    }
    .fields {
      width: 100%;
    }
  }
  @media (hover: none) {
    .cover-hover {
      opacity: 1;
      background: rgba(0, 0, 0, 0.35);
    }
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 16px;
  }
  .label {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 15px;
  }
  .label small {
    font-size: 13px;
    color: var(--text-dim);
  }
</style>
