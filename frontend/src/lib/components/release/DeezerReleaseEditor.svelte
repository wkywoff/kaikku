<script>
  import { onMount, onDestroy, tick } from 'svelte';
  import { api } from '../../api.js';
  import { t } from '../../i18n.js';
  import { paths, guardLeave } from '../../stores/nav.js';
  import { toast } from '../../stores/toast.js';
  import { openMenu } from '../../stores/contextMenu.js';
  import { setRouteTitle } from '../../stores/title.js';
  import { pageTint } from '../../stores/theme.js';
  import { clearPageCaches } from '../../lru.js';
  import { toSquareJpeg } from '../../image.js';
  import { lang } from '../../stores/settings.js';
  import { recordTypeLabel, tracksCount, longDuration, year } from '../../format.js';
  import { createNewArtists, finishRow, rowFromCatalog, isLinked, withoutTwin } from '../../uploads.js';
  import { renewRows, saveTypedLyrics, typedText, unchangedSince } from '../../releaseForm.js';
  import EditShell from './EditShell.svelte';
  import SpotifyAlbumField from './SpotifyAlbumField.svelte';
  import ReleaseSide from './ReleaseSide.svelte';
  import ReleaseDetails from './ReleaseDetails.svelte';
  import VersionField from './VersionField.svelte';
  import TrackRows from '../upload/TrackRows.svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import Eye from '@lucide/svelte/icons/eye';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import ExternalLink from '@lucide/svelte/icons/external-link';

  export let id;

  pageTint().none();

  let loading = true;
  let error = '';
  let libId = null;
  let item = null;
  let title = '';
  let artists = [];
  let artistQuery = '';
  let recordType = 'album';
  let releaseDate = '';
  let hidden = false;
  let versionOf = null;
  let rows = null;
  let server = '';
  let newImage = null;
  let newImageUrl = null;
  let saving = false;
  let editingTrack = null;
  let uploading = false;
  let badTitles = false;

  const ref = (a) => ({ id: String(a.id), name: a.name, picture_url: a.picture_url || null });
  const ids = (list) => list.map((a) => a.id);
  const isBonus = (r) => !!r.id && !r.sep && !isLinked(r);
  const bonusBody = (r) => ({ id: r.id, title: r.title.trim(), explicit: r.explicit, artists: r.artists ? ids(r.artists) : null });

  const formOf = (f, skip = () => false) =>
    JSON.stringify({
      title: f.title.trim(),
      artists: ids(f.artists),
      record_type: f.recordType,
      released_at: f.releaseDate,
      version_of: f.versionOf ? String(f.versionOf.id) : '',
      tracklist: f.rows ? f.rows.filter((r) => r.id && !skip(r)).map((r) => r.id) : null,
      bonus: f.rows ? f.rows.filter((r) => isBonus(r) && !skip(r)).map(bonusBody) : [],
    });
  $: current = formOf({ title, artists, recordType, releaseDate, versionOf, rows });
  const asItIs = () => ({ form: current, image: newImage });
  $: lyricsDirty = !!rows?.some((r) => r.lyrics !== undefined && r.lyrics !== r.lyricsInitial);
  $: dirty = !!server && (current !== server || !!newImage || lyricsDirty);
  $: if (badTitles && !rows?.some((r) => isBonus(r) && !r.title.trim())) badTitles = false;
  $: setRouteTitle(`releaseEdit:${id}`, title.trim() || id);

  async function load(start, known = null) {
    if (!libId) libId = (await api.claim('album', id)).id;
    const album = known || (await api.getAlbum(libId));
    let failure = null;
    const tracks = await loadTracks().catch((e) => {
      failure = e;
      return null;
    });
    take(album, tracks, start);
    if (failure && rows) throw failure;
  }

  function take(album, tracks, start) {
    const before = JSON.parse(start.form);
    const justIn = (r) => isBonus(r) && !before.tracklist?.includes(r.id);
    const unchanged = unchangedSince(start.form, formOf({ title, artists, recordType, releaseDate, versionOf, rows }, justIn));
    const saved = {
      title: album.title,
      artists: (album.artists || []).map(ref),
      recordType: album.record_type || 'album',
      releaseDate: album.released_at || '',
      versionOf: album.version_of ? { id: album.version_of, title: album.version_of } : null,
      rows: tracks,
    };
    const { tracklist, bonus } = server ? JSON.parse(server) : {};
    server = formOf(saved);
    if (!tracks && tracklist) patchSaved(() => ({ tracklist, bonus }));
    item = album;
    hidden = !!album.hidden;
    if (unchanged('title')) title = typedText(title, saved.title);
    if (unchanged('artists')) artists = saved.artists;
    if (unchanged('record_type')) recordType = saved.recordType;
    if (unchanged('released_at')) releaseDate = saved.releaseDate;
    if (unchanged('version_of')) showVersion(saved.versionOf);
    if (tracks && unchanged('tracklist', 'bonus')) rows = renewRows(rows || [], tracks, { justIn });
    dropImage(start.image);
  }

  function showVersion(main) {
    if (versionOf?.id === main?.id) return;
    versionOf = main;
    if (!main) return;
    api.discoverAlbum(main.id).then(
      ({ album }) => {
        if (versionOf === main) versionOf = album;
      },
      () => {},
    );
  }

  async function open() {
    try {
      await load(asItIs());
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function loadTracks() {
    const { tracks } = await api.albumForEditor(id);
    const saved = tracks.map((tr) => rowFromCatalog(tr, id));
    await Promise.all(
      saved.filter(isBonus).map(async (r) => {
        try {
          const st = await api.getOwnTrack(r.id);
          r.artists = st.artists ? st.artists.map(ref) : null;
        } catch {
        }
      }),
    );
    return saved;
  }

  function dropImage(image = newImage) {
    if (newImage !== image) return;
    if (newImageUrl) URL.revokeObjectURL(newImageUrl);
    newImage = newImageUrl = null;
  }

  async function pickImage(file) {
    try {
      const blob = await toSquareJpeg(file);
      dropImage();
      newImage = blob;
      newImageUrl = URL.createObjectURL(blob);
    } catch {
      toast($t('edit.badImage'), 'error');
    }
  }

  async function removeCover() {
    if (newImage) return dropImage();
    if (!confirm($t('edit.removeCoverConfirm'))) return;
    try {
      item = await api.deleteAlbumCover(libId);
      clearPageCaches();
      toast($t('upload.coverRemoved'));
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  async function save() {
    if (!title.trim()) return toast($t('edit.nameRequired'), 'error');
    if (!artists.length) return toast($t('upload.missingPrefix', { list: $t('upload.missing.artists') }), 'error');
    if (rows?.some((r) => isBonus(r) && !r.title.trim())) {
      badTitles = true;
      return toast($t('upload.missingPrefix', { list: $t('upload.missing.track_titles') }), 'error');
    }
    saving = true;
    try {
      const created = await createNewArtists(() => [artists, ...songs.map((r) => r.artists)], api.createArtist);
      artists = created(artists);
      for (const r of songs) r.artists = created(r.artists);
      rows = rows;
      await tick();
      const start = asItIs();
      const was = JSON.parse(server);
      const now = JSON.parse(start.form);
      for (const b of now.bonus) {
        const before = was.bonus.find((x) => x.id === b.id);
        if (!before || JSON.stringify(before) !== JSON.stringify(b)) await api.saveOwnTrack(b.id, { title: b.title, explicit: b.explicit, artists: b.artists });
      }
      await saveTypedLyrics(songs, api.saveTrackLyrics);
      rows = rows;
      const fields = { title: now.title, released_at: now.released_at, record_type: now.record_type };
      if (now.artists.join() !== was.artists.join()) fields.artists = now.artists;
      if (now.tracklist && now.tracklist.join() !== was.tracklist?.join()) fields.tracklist = now.tracklist;
      if (now.version_of !== was.version_of) fields.version_of = now.version_of;
      let album = await api.updateAlbum(libId, fields);
      if (start.image) album = await api.uploadAlbumCover(libId, start.image);
      server = start.form;
      clearPageCaches();
      await load(start, album).catch(() => {});
      toast($t('upload.saved'));
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      saving = false;
    }
  }

  async function toggleHidden() {
    try {
      const res = await api.setAlbumHidden(id, !hidden);
      hidden = res.hidden;
      clearPageCaches();
      toast($t(hidden ? 'admin.releaseHidden' : 'admin.releaseShown'));
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  async function refreshFromDeezer() {
    if (dirty && !confirm($t('upload.leaveConfirm'))) return;
    const start = asItIs();
    try {
      await api.refreshAlbum(id);
      clearPageCaches();
      await load(start);
      toast($t('admin.releaseRefreshed'));
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  async function reset() {
    if (!confirm($t('edit.resetConfirm'))) return;
    const start = asItIs();
    try {
      const album = await api.resetAlbum(libId);
      clearPageCaches();
      await load(start, album);
      toast($t('edit.resetDone'));
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  function moreMenu(e) {
    openMenu(e, [
      { label: $t('upload.openRelease'), icon: ExternalLink, href: paths.album(id) },
      { label: $t(hidden ? 'admin.showRelease' : 'admin.hideRelease'), icon: hidden ? Eye : EyeOff, onClick: toggleHidden },
      { label: $t('admin.refreshRelease'), icon: RefreshCw, onClick: refreshFromDeezer },
      ...(item?.edited || item?.cover_custom ? [{ separator: true }, { label: $t('edit.reset'), icon: RotateCcw, danger: true, onClick: reset }] : []),
    ]);
  }

  async function trackSaved(trackId) {
    editingTrack = null;
    clearPageCaches();
    try {
      const tr = await api.discoverTrack(trackId);
      const row = rows.find((r) => r.id === trackId);
      if (row) Object.assign(row, rowFromCatalog(tr, id), { key: row.key });
      rows = rows;
    } catch {
    }
  }

  function patchSaved(change) {
    const was = JSON.parse(server);
    server = JSON.stringify({ ...was, ...change(was) });
  }

  function bonusUploaded({ row, result }) {
    const fresh = rowFromCatalog(result.track, id);
    finishRow(row, fresh);
    rows = withoutTwin(rows, row);
    patchSaved((was) => ({
      tracklist: [...(was.tracklist || []).filter((tid) => tid !== row.id), row.id],
      bonus: [...was.bonus.filter((b) => b.id !== row.id), bonusBody(fresh)],
    }));
    clearPageCaches();
  }

  async function deleteBonus(row) {
    if (!confirm($t('upload.deleteTrackConfirm', { title: row.title }))) return;
    try {
      await api.deleteUploadTrack(row.id);
      rows = rows.filter((r) => r !== row);
      patchSaved((was) => ({ tracklist: (was.tracklist || []).filter((tid) => tid !== row.id), bonus: was.bonus.filter((b) => b.id !== row.id) }));
      clearPageCaches();
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  const uploadItem = (item, onProgress, signal) =>
    item.video ? api.addAlbumYouTube(id, item.video, { signal }) : api.addAlbumAudio(id, item.file, { onProgress, signal });

  const unguard = guardLeave(() => (!dirty && !uploading) || confirm($t('upload.leaveConfirm')));
  function beforeUnload(e) {
    if (dirty || uploading) e.preventDefault();
  }
  onMount(open);
  onDestroy(() => {
    unguard();
    dropImage();
  });

  $: songs = (rows || []).filter((r) => r.id);
  $: totalSec = songs.reduce((sum, r) => sum + r.durationMs, 0) / 1000;
  $: kindLine = [recordTypeLabel(recordType, $lang), year(releaseDate)].filter(Boolean).join(' • ');
  $: coverUrl = newImageUrl || item?.image_url || '';
</script>

<svelte:window on:beforeunload={beforeUnload} />

<EditShell backHref={paths.album(id)} backLabel={$t('edit.backToRelease')} title={title.trim() || item?.title || ''} legend={$t('edit.deezerLegend')} {loading} {error}>
  <svelte:fragment slot="chips">
    <span class="chip">Deezer</span>
    {#if item?.edited || item?.cover_custom}<span class="chip">{$t('edit.editedChip')}</span>{/if}
    {#if hidden}<span class="chip warn"><EyeOff size={14} /> {$t('edit.hiddenChip')}</span>{/if}
  </svelte:fragment>

  <svelte:fragment slot="side">
    <ReleaseSide
      {coverUrl}
      hint={$t(newImage ? 'edit.coverPending' : 'edit.coverHint')}
      {kindLine}
      title={title.trim()}
      artists={artists.map((a) => a.name).join(', ')}
      meta={rows ? `${tracksCount(songs.length, $lang)}${totalSec ? `, ${longDuration(totalSec, $lang)}` : ''}` : ''}
      removeLabel={newImage ? $t('edit.dropNewCover') : item?.cover_custom ? $t('edit.removeCover') : ''}
      on:file={(e) => pickImage(e.detail)}
      on:remove={removeCover}
    />
  </svelte:fragment>

  <ReleaseDetails bind:title bind:artists bind:artistQuery bind:recordType bind:releaseDate />

  <section class="card">
    <h2>{$t('upload.tracks')}{#if songs.length}<span class="count">{songs.length}</span>{/if}</h2>
    {#if rows}
      <TrackRows
        bind:rows
        bind:uploading
        albumId={id}
        upload={uploadItem}
        releaseArtists={artists}
        invalidTitles={badTitles}
        discs={false}
        keepOne
        dropHint={$t('edit.bonusAudioHint')}
        on:edit={(e) => (editingTrack = e.detail.id)}
        on:uploaded={(e) => bonusUploaded(e.detail)}
        on:remove={(e) => deleteBonus(e.detail)}
      />
    {:else}
      <p class="muted">{$t('edit.noTracklist')}</p>
    {/if}
  </section>

  <VersionField bind:versionOf selfId={id} hint={$t('edit.versionHint')} />

  <SpotifyAlbumField albumId={id} />

  <svelte:fragment slot="bar">
    <p class="status">{$t(dirty ? 'upload.unsaved' : 'edit.allSaved')}</p>
    <div class="buttons">
      <button type="button" class="icon-btn" title={$t('menu.more')} aria-label={$t('menu.more')} on:click={moreMenu}><Ellipsis size={22} /></button>
      <button type="button" class="pill primary lg" disabled={!dirty || saving} on:click={save}>
        {#if saving}<LoaderCircle class="spin" size={16} />{/if}{$t('upload.save')}
      </button>
    </div>
  </svelte:fragment>
</EditShell>

{#if editingTrack}
  {#await import('../EditDialog.svelte') then m}
    <svelte:component this={m.default} kind="track" deezerId={editingTrack} albumId={id} inEditor on:close={() => (editingTrack = null)} on:saved={() => trackSaved(editingTrack)} />
  {/await}
{/if}

<style>
  .muted {
    margin: 0;
    font-size: 14px;
    color: var(--text-dim);
  }
</style>
