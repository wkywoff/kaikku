<script>
  import { onMount, createEventDispatcher } from 'svelte';
  import { api } from '../api.js';
  import { t } from '../i18n.js';
  import { toSquareJpeg, toHeaderJpeg, headerFit, HEADER_WIDTH, HEADER_HEIGHT, HEADER_MIN_WIDTH, HEADER_MIN_HEIGHT } from '../image.js';
  import Dialog from './Dialog.svelte';
  import ImageSource from './ImageSource.svelte';
  import ImageUp from '@lucide/svelte/icons/image-up';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import ArtistPicker from './upload/ArtistPicker.svelte';
  import { createNewArtists } from '../uploads.js';
  import Download from '@lucide/svelte/icons/download';
  import FileMusic from '@lucide/svelte/icons/file-music';
  import MicVocal from '@lucide/svelte/icons/mic-vocal';
  import { sized } from '../imageproxy.js';
  import { toast } from '../stores/toast.js';
  import { forgetLyrics } from './LyricsView.svelte';
  import { clearPageCaches } from '../lru.js';
  import { trackIdFrom, isShortDeezerLink, isLocalId, spotifyArtistUrl } from '../links.js';
  import { AUDIO_ACCEPT, MAX_AUDIO_BYTES } from '../uploads.js';
  import { paths, link } from '../stores/nav.js';
  import Pencil from '@lucide/svelte/icons/pencil';

  export let kind;
  export let id = null;
  export let deezerId = null;
  export let albumId = null;
  const byDeezer = kind === 'track';
  const own = kind === 'track' && isLocalId(deezerId);

  const dispatch = createEventDispatcher();

  let item = null;
  let error = '';
  let busy = false;
  let name = '';
  let trackNo = '';
  let discNo = '';
  let explicit = false;
  let artists = [];
  let initial = { name: '', trackNo: null, discNo: null, explicit: false, artists: '' };
  let toolBusy = '';
  let newImage = null;
  let newImageUrl = null;
  let imageSource;
  let audioInput;
  let uploadPct = null;
  let swapLink = '';
  let ownArtists = false;
  let lyrics;
  let lyricsInitial = '';
  let spotify = null;
  let spotifyLink = '';
  let spotifyInitial = '';
  let headerSource;
  let newHeader = null;
  let newHeaderUrl = null;
  let headerAction = '';
  let headerWarning = '';

  $: savedHeader = item && !item.header_hidden ? item.header_url || item.spotify_header_url || '' : '';
  $: shownHeader = { upload: newHeaderUrl, hide: '', spotify: item?.spotify_header_url || '' }[headerAction] ?? savedHeader;
  $: headerAuto = headerAction ? headerAction !== 'spotify' : !!(item?.header_custom || item?.header_hidden);

  $: fromElsewhere = kind === 'track' && !own && !!albumId && !!item?.album_id && String(item.album_id) !== String(albumId);
  $: imageUrl = newImageUrl || (kind === 'track' ? null : sized(item?.image_url, 300));
  $: customImage = kind === 'artist' ? item?.picture_custom : item?.cover_custom;
  $: canReset = !own && (byDeezer || !!item?.deezer_id) && !isLocalId(item?.deezer_id) && (item?.edited || customImage);

  onMount(() => {
    load();
    return () => {
      if (newImageUrl) URL.revokeObjectURL(newImageUrl);
      if (newHeaderUrl) URL.revokeObjectURL(newHeaderUrl);
    };
  });

  async function load() {
    try {
      if (own) {
        item = await api.getOwnTrack(deezerId);
        api.trackLyricsText(deezerId).then(
          (r) => (lyrics = lyricsInitial = r.text || ''),
          () => (lyrics = lyricsInitial = ''),
        );
      } else if (byDeezer) item = await api.getDeezerTrackEdit(deezerId);
      else {
        if (!id) id = (await api.claim(kind, deezerId)).id;
        item = await api.getArtist(id);
        if (deezerId && !isLocalId(deezerId)) api.artistSpotify(deezerId).then(showSpotify, () => (spotify = null));
      }
      fill(item);
    } catch (e) {
      error = e.message;
    }
  }

  function fill(it) {
    name = kind === 'artist' ? it.name : it.title;
    trackNo = it.track_no ?? '';
    discNo = it.disc_no ?? '';
    explicit = !!it.explicit;
    artists = (it.artists || (own && it.release_artists) || []).map((a) => ({ id: String(a.id), name: a.name, picture_url: a.picture_url || null }));
    ownArtists = own && !!it.artists;
    initial = { name, trackNo: numberOrNull(trackNo), discNo: numberOrNull(discNo), explicit, artists: ids(artists) };
  }

  function showSpotify(link) {
    spotify = link;
    spotifyLink = spotifyInitial = link.spotify_id ? spotifyArtistUrl(link.spotify_id) : '';
  }

  $: spotifyHint = !spotify
    ? ''
    : spotify.matched_by === 'manual'
      ? $t(spotify.spotify_id ? 'edit.spotifyByHand' : 'edit.spotifyUnlinked')
      : $t(!spotify.spotify_id ? 'edit.spotifyNotFound' : spotify.matched_by === 'name' ? 'edit.spotifyByName' : 'edit.spotifyByIsrc');

  async function spotifyAuto() {
    toolBusy = 'spotify';
    error = '';
    try {
      showSpotify(await api.resetArtistSpotify(deezerId));
      clearPageCaches();
    } catch (e) {
      error = e.message;
    } finally {
      toolBusy = '';
    }
  }

  const ids = (list) => list.map((a) => a.id).join(',');
  const numberOrNull = (value) => (value === '' || value == null ? null : Number(value));
  $: editCredits = kind !== 'artist' && (own ? ownArtists : !!item?.artists?.length);

  let videoLink = '';
  async function useVideo() {
    toolBusy = 'video';
    error = '';
    try {
      await api.setTrackVideo(deezerId, videoLink);
      videoLink = '';
      toast($t('edit.videoQueued'));
    } catch (e) {
      error = e.message;
    } finally {
      toolBusy = '';
    }
  }

  async function redownload() {
    toolBusy = 'audio';
    error = '';
    try {
      await api.redownloadTrack(deezerId);
      toast($t('edit.redownloadQueued'));
    } catch (e) {
      error = e.message;
    } finally {
      toolBusy = '';
    }
  }

  let youtubeLink = '';
  async function replaceFromYouTube() {
    toolBusy = 'youtube';
    error = '';
    try {
      await api.replaceTrackYouTube(deezerId, youtubeLink.trim());
      youtubeLink = '';
      toast($t('edit.audioReplaced'));
    } catch (err) {
      error = err.message;
    } finally {
      toolBusy = '';
    }
  }

  async function uploadAudio(e) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!file) return;
    error = '';
    if (file.size > MAX_AUDIO_BYTES) {
      error = $t('edit.audioTooBig');
      return;
    }
    toolBusy = 'upload';
    uploadPct = 0;
    try {
      if (own) await api.replaceTrackAudio(deezerId, file, { onProgress: (p) => (uploadPct = p) });
      else await api.uploadTrackAudio(deezerId, file, (p) => (uploadPct = p));
      toast($t('edit.audioReplaced'));
    } catch (err) {
      error = err.status === 413 ? $t('edit.audioTooBig') : err.message;
    } finally {
      toolBusy = '';
      uploadPct = null;
    }
  }

  async function swapTrack() {
    error = '';
    if (isShortDeezerLink(swapLink)) {
      error = $t('edit.shortLink');
      return;
    }
    const id = trackIdFrom(swapLink);
    if (!id) {
      error = $t('edit.badTrackLink');
      return;
    }
    toolBusy = 'swap';
    try {
      await api.replaceAlbumTrack(albumId, deezerId, id);
      clearPageCaches();
      toast($t('edit.trackReplaced'));
      dispatch('saved');
    } catch (e) {
      error = e.message;
    } finally {
      toolBusy = '';
    }
  }

  async function refreshLyrics() {
    toolBusy = 'lyrics';
    error = '';
    try {
      const r = await api.refreshLyrics(deezerId);
      forgetLyrics(deezerId);
      toast($t(r.lyrics?.lines?.length ? 'edit.lyricsFound' : 'edit.lyricsNone'));
    } catch (e) {
      error = e.message;
    } finally {
      toolBusy = '';
    }
  }

  async function pickImage(file) {
    error = '';
    try {
      newImage = await toSquareJpeg(file);
      if (newImageUrl) URL.revokeObjectURL(newImageUrl);
      newImageUrl = URL.createObjectURL(newImage);
    } catch {
      error = $t('edit.badImage');
    }
  }

  async function pickHeader(file) {
    error = '';
    try {
      const { blob, width, height } = await toHeaderJpeg(file);
      newHeader = blob;
      if (newHeaderUrl) URL.revokeObjectURL(newHeaderUrl);
      newHeaderUrl = URL.createObjectURL(blob);
      headerAction = 'upload';
      const fit = headerFit(width, height);
      headerWarning = fit.small ? $t('edit.headerSmall', { w: width, h: height }) : fit.shape ? $t('edit.headerShape') : '';
    } catch {
      error = $t('edit.badImage');
    }
  }

  function setHeader(action) {
    headerAction = action;
    headerWarning = '';
  }

  async function saveHeader() {
    if (headerAction === 'upload') await api.uploadArtistHeader(id, newHeader);
    else if (headerAction) await api.removeArtistHeader(id, headerAction === 'hide');
  }

  async function save() {
    error = '';
    if (!name.trim()) {
      error = $t('edit.nameRequired');
      return;
    }
    busy = true;
    try {
      if (editCredits) [artists] = await createNewArtists([artists], api.createArtist);
      if (kind === 'artist') {
        if (name.trim() !== initial.name.trim()) await api.updateArtist(id, { name });
        if (newImage) await api.uploadArtistPicture(id, newImage);
        await saveHeader();
        if (spotify && spotifyLink.trim() !== spotifyInitial) await api.setArtistSpotify(deezerId, spotifyLink.trim());
      } else if (own) {
        await api.saveOwnTrack(deezerId, { title: name, explicit, artists: ownArtists ? artists.map((a) => a.id) : null });
        if (lyrics !== undefined && lyrics !== lyricsInitial) await api.saveTrackLyrics(deezerId, lyrics);
      } else {
        const numbers = { track_no: numberOrNull(trackNo), disc_no: numberOrNull(discNo) };
        const renamed = name.trim() !== initial.name.trim();
        const renumbered = numbers.track_no !== initial.trackNo || numbers.disc_no !== initial.discNo;
        const fields = renamed || renumbered ? { title: name, ...numbers } : {};
        if (editCredits && ids(artists) !== initial.artists) fields.artists = artists.map((a) => a.id);
        if (explicit !== initial.explicit) fields.explicit = explicit;
        await api.updateDeezerTrack(deezerId, fields);
      }
      clearPageCaches();
      dispatch('saved');
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  async function reset() {
    if (!confirm($t('edit.resetConfirm'))) return;
    busy = true;
    error = '';
    try {
      if (kind === 'artist') await api.resetArtist(id);
      else await api.resetDeezerTrack(deezerId);
      clearPageCaches();
      dispatch('saved');
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  const titles = { artist: 'edit.artistTitle', track: 'edit.trackTitle' };
</script>

<Dialog title={$t(titles[kind])} locked={busy} onSubmit={save} on:close={() => dispatch('close')}>
  {#if !item && !error}
    <div class="loading"><LoaderCircle class="spin" size={24} /></div>
  {:else if item}
    <div class="body" class:with-image={kind !== 'track'}>
      {#if kind !== 'track'}
        <div class="image-col">
          <button type="button" class="image" class:round={kind === 'artist'} disabled={busy} on:click={() => imageSource.choose()} title={$t('edit.chooseImage')}>
            {#if imageUrl}<img src={imageUrl} alt="" />{/if}
            <span class="image-overlay"><ImageUp size={28} /><span>{$t('edit.chooseImage')}</span></span>
          </button>
          <ImageSource bind:this={imageSource} disabled={busy} on:image={(e) => pickImage(e.detail)} />
        </div>
      {/if}

      <div class="fields">
        <label>
          <span>{kind === 'artist' ? $t('edit.name') : $t('edit.title')}</span>
          <!-- svelte-ignore a11y_autofocus -->
          <input class="input" type="text" bind:value={name} maxlength="300" autofocus />
        </label>

        {#if own}
          <label class="check">
            <input type="checkbox" bind:checked={explicit} />
            <span>{$t('edit.explicit')}</span>
          </label>
        {:else if kind === 'track'}
          {#if fromElsewhere}
            <small class="hint">{$t('edit.fromOtherRelease', { album: item.album })}</small>
          {:else}
            <div class="row2">
              <label>
                <span>{$t('edit.trackNo')}</span>
                <input class="input" type="number" min="1" max="999" bind:value={trackNo} />
              </label>
              <label>
                <span>{$t('edit.discNo')}</span>
                <input class="input" type="number" min="1" max="99" bind:value={discNo} />
              </label>
            </div>
          {/if}
          <label class="check">
            <input type="checkbox" bind:checked={explicit} />
            <span>{$t('edit.explicit')}</span>
          </label>
        {/if}
      </div>
    </div>

    {#if own}
      <div class="credits">
        <label class="check">
          <input type="checkbox" bind:checked={ownArtists} on:change={() => !ownArtists && (artists = (item.release_artists || []).map((a) => ({ id: String(a.id), name: a.name, picture_url: a.picture_url || null })))} />
          <span>{$t('upload.ownTrackArtists')}<small>{ownArtists ? $t('upload.ownTrackArtistsHint') : $t('upload.asRelease', { names: (item.release_artists || []).map((a) => a.name).join(', ') || '—' })}</small></span>
        </label>
      </div>
    {/if}

    {#if kind === 'artist'}
      <div class="credits">
        <span class="caption">{$t('edit.header')}</span>
        <button type="button" class="image header-preview" disabled={busy} on:click={() => headerSource.choose()} title={$t('edit.chooseImage')}>
          {#if shownHeader}<img src={sized(shownHeader, 640)} alt="" />{:else}<span class="header-empty">{$t('edit.headerNone')}</span>{/if}
          <span class="image-overlay"><ImageUp size={24} /><span>{$t('edit.chooseImage')}</span></span>
        </button>
        <ImageSource bind:this={headerSource} catchPaste={false} align="start" disabled={busy} on:image={(e) => pickHeader(e.detail)} />
        <small class="hint">{$t('edit.headerHint', { w: HEADER_WIDTH, h: HEADER_HEIGHT, minW: HEADER_MIN_WIDTH, minH: HEADER_MIN_HEIGHT })}</small>
        {#if headerWarning}<small class="hint warn">{headerWarning}</small>{/if}
        {#if shownHeader || headerAuto}
          <div class="header-actions">
            {#if shownHeader}<button type="button" class="text-btn" disabled={busy} on:click={() => setHeader('hide')}>{$t('edit.headerHide')}</button>{/if}
            {#if headerAuto}
              <button type="button" class="text-btn" disabled={busy} on:click={() => setHeader('spotify')}>
                {$t(item.spotify_header_url ? 'edit.headerSpotify' : 'edit.headerReset')}
              </button>
            {/if}
          </div>
        {/if}
      </div>
    {/if}

    {#if spotify}
      <div class="credits">
        <label class="caption" for="edit-spotify">Spotify</label>
        <input id="edit-spotify" class="input" type="url" inputmode="url" bind:value={spotifyLink} placeholder={$t('edit.spotifyPlaceholder')} />
        <small class="hint">
          {spotifyHint}
          {#if spotify.matched_by === 'manual'}
            <button type="button" class="text-btn" disabled={!!toolBusy} on:click={spotifyAuto}>{$t('edit.spotifyAuto')}</button>
          {/if}
        </small>
      </div>
    {/if}

    {#if editCredits}
      <div class="credits">
        <span class="caption">{$t('edit.artists')}</span>
        <ArtistPicker bind:artists invalid={!artists.length} inputId="edit-artists" label={$t('edit.artists')} />
      </div>
    {/if}

    {#if kind === 'track' && albumId && !isLocalId(albumId) && !own}
      <div class="credits">
        <span class="caption">{$t('edit.swapTrack')}</span>
        <div class="add-artist">
          <input class="input" type="text" bind:value={swapLink} placeholder={$t('edit.trackLink')} on:keydown={(e) => e.key === 'Enter' && (e.preventDefault(), swapTrack())} />
          <button type="button" class="pill outline lg" disabled={!swapLink.trim() || !!toolBusy} on:click={swapTrack}>
            {#if toolBusy === 'swap'}<LoaderCircle class="spin" size={16} />{/if}
            {$t('edit.replace')}
          </button>
        </div>
        <small class="hint">{$t('edit.swapHint')}</small>
      </div>
    {/if}

    {#if own}
      <label class="credits lyrics">
        <span class="caption">{$t('upload.lyrics')}</span>
        {#if lyrics === undefined}
          <LoaderCircle class="spin" size={16} />
        {:else}
          <textarea class="input" rows="6" maxlength="60000" bind:value={lyrics}></textarea>
        {/if}
        <small class="hint">{$t('upload.lyricsHint')}</small>
      </label>
      <div class="tools">
        <button type="button" class="pill outline lg" disabled={!!toolBusy} on:click={() => audioInput.click()}>
          {#if toolBusy === 'upload'}<LoaderCircle class="spin" size={16} />{:else}<FileMusic size={16} />{/if}
          {#if uploadPct === null}{$t('upload.replaceAudio')}
          {:else if uploadPct < 1}{$t('edit.uploading', { pct: Math.floor(uploadPct * 100) })}
          {:else}{$t('edit.preparing')}{/if}
        </button>
        <input bind:this={audioInput} type="file" accept={AUDIO_ACCEPT} hidden on:change={uploadAudio} />
        <a class="pill outline lg" href={paths.releaseEdit(item.album_id)} use:link on:click={() => dispatch('close')}><Pencil size={16} /> {$t('upload.editRelease')}</a>
      </div>
      <div class="credits">
        <span class="caption">{$t('upload.replaceFromYouTube')}</span>
        <div class="add-artist">
          <input class="input" type="url" inputmode="url" bind:value={youtubeLink} placeholder={$t('upload.youtubeVideoPlaceholder')}
            on:keydown={(e) => e.key === 'Enter' && (e.preventDefault(), replaceFromYouTube())} />
          <button type="button" class="pill outline lg" disabled={!youtubeLink.trim() || !!toolBusy} on:click={replaceFromYouTube}>
            {#if toolBusy === 'youtube'}<LoaderCircle class="spin" size={16} />{/if}
            {$t('upload.replaceShort')}
          </button>
        </div>
        <small class="hint">{$t('upload.replaceFromYouTubeHint')}</small>
      </div>
    {:else if kind === 'track'}
      <div class="credits">
        <span class="caption">{$t('edit.video')}</span>
        <div class="add-artist">
          <input class="input" type="url" inputmode="url" bind:value={videoLink} placeholder={$t('missing.videoPlaceholder')} on:keydown={(e) => e.key === 'Enter' && (e.preventDefault(), useVideo())} />
          <button type="button" class="pill outline lg" disabled={!videoLink.trim() || !!toolBusy} on:click={useVideo}>
            {#if toolBusy === 'video'}<LoaderCircle class="spin" size={16} />{/if}
            {$t('missing.useVideo')}
          </button>
        </div>
        <small class="hint">{$t('edit.videoHint')}</small>
      </div>
      <div class="tools">
        {#if item.library_id}
          <button type="button" class="pill outline lg" disabled={!!toolBusy} on:click={redownload}>
            {#if toolBusy === 'audio'}<LoaderCircle class="spin" size={16} />{:else}<Download size={16} />{/if}
            {$t('edit.redownload')}
          </button>
        {/if}
        <button type="button" class="pill outline lg" disabled={!!toolBusy} on:click={() => audioInput.click()}>
          {#if toolBusy === 'upload'}<LoaderCircle class="spin" size={16} />{:else}<FileMusic size={16} />{/if}
          {#if uploadPct === null}{$t('edit.uploadAudio')}
          {:else if uploadPct < 1}{$t('edit.uploading', { pct: Math.floor(uploadPct * 100) })}
          {:else}{$t('edit.preparing')}{/if}
        </button>
        <input bind:this={audioInput} type="file" accept="audio/*,.flac,.m4a,.mp3,.wav,.ogg,.opus,.aac,.alac,.aiff" hidden on:change={uploadAudio} />
        <button type="button" class="pill outline lg" disabled={!!toolBusy} on:click={refreshLyrics}>
          {#if toolBusy === 'lyrics'}<LoaderCircle class="spin" size={16} />{:else}<MicVocal size={16} />{/if}
          {$t('edit.refreshLyrics')}
        </button>
      </div>
    {/if}
  {/if}

  {#if error}<p class="error-text">{error}</p>{/if}

  <svelte:fragment slot="footer">
    {#if canReset}
      <button type="button" class="text-btn" on:click={reset} disabled={busy}><RotateCcw size={16} /> {$t('edit.reset')}</button>
    {/if}
    <button type="submit" class="pill primary lg" disabled={busy || !item || (editCredits && !artists.length)}>
      {#if busy}<LoaderCircle class="spin" size={16} />{/if}
      {$t('edit.save')}
    </button>
  </svelte:fragment>
</Dialog>

<style>
  .loading {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    padding: 40px 0;
  }
  .body {
    display: flex;
    gap: 20px;
  }
  .image-col {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    width: 180px;
    flex-shrink: 0;
  }
  .image {
    position: relative;
    width: 180px;
    height: 180px;
    border-radius: var(--radius-sm);
    overflow: hidden;
    background: var(--bg-press);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.5);
  }
  .image.round {
    border-radius: 50%;
  }
  .image img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .image-overlay {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
    font-size: 13px;
    font-weight: 600;
    background: rgba(0, 0, 0, 0.6);
    opacity: 0;
    transition: opacity 0.15s;
  }
  .image:focus-visible .image-overlay {
    opacity: 1;
  }
  @media (hover: hover) {
    .image:hover .image-overlay {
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
  .row2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .lyrics {
    font-weight: 400;
  }
  .check {
    flex-direction: row;
    align-items: flex-start;
    gap: 10px;
    font-size: 14px;
    color: var(--text);
    cursor: pointer;
  }
  .check input {
    width: 18px;
    height: 18px;
    margin: 1px 0 0;
    padding: 0;
    accent-color: var(--accent);
  }
  .check small {
    display: block;
    margin-top: 2px;
    font-size: 12px;
    font-weight: 400;
    color: var(--text-dim);
  }
  .credits {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .caption {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
    margin-bottom: 2px;
  }
  .hint {
    font-size: 12px;
    color: var(--text-dim);
  }
  .hint.warn {
    color: var(--text);
  }
  .image.header-preview {
    width: 100%;
    height: auto;
    aspect-ratio: 2660 / 1140;
    box-shadow: none;
  }
  .header-empty {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100%;
    font-size: 13px;
    color: var(--text-faint);
  }
  .header-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
  }
  .add-artist {
    display: flex;
    gap: 8px;
    margin-top: 4px;
  }
  .add-artist input {
    flex: 1;
    min-width: 0;
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  @media (max-width: 560px) {
    .body {
      flex-direction: column;
      align-items: center;
    }
    .fields {
      width: 100%;
    }
  }
</style>
