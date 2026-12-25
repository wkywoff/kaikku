<script>
  import { onMount, onDestroy, tick } from 'svelte';
  import { api } from '../../api.js';
  import { t } from '../../i18n.js';
  import { paths, navigate, guardLeave } from '../../stores/nav.js';
  import { toast } from '../../stores/toast.js';
  import { openMenu } from '../../stores/contextMenu.js';
  import { setRouteTitle } from '../../stores/title.js';
  import { pageTint } from '../../stores/theme.js';
  import { clearPageCaches } from '../../lru.js';
  import { toSquareJpeg } from '../../image.js';
  import { lang } from '../../stores/settings.js';
  import { recordTypeLabel, tracksCount, longDuration, year } from '../../format.js';
  import { recordTypeFor, typeIsChosen, dateIsChosen, missingForPublish, prefillFromTags, discsOf, createNewArtists, finishRow, rowFromCatalog, withLast, withoutTwin } from '../../uploads.js';
  import { renewRows, saveTypedLyrics, typedText, unchangedSince } from '../../releaseForm.js';
  import TrackRows from '../upload/TrackRows.svelte';
  import EditShell from './EditShell.svelte';
  import ReleaseSide from './ReleaseSide.svelte';
  import ReleaseDetails from './ReleaseDetails.svelte';
  import VersionField from './VersionField.svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import ExternalLink from '@lucide/svelte/icons/external-link';

  export let id;

  pageTint().none();

  let loading = true;
  let error = '';
  let title = '';
  let artists = [];
  let recordType = 'single';
  let recordTouched = false;
  let releaseDate = '';
  let coverUrl = '';
  let coverFromFile = false;
  let draft = true;
  let owner = '';
  let artistQuery = '';
  const touched = { title: false, releaseDate: false };
  const madeArtists = new Map();
  let rows = [];
  let sepSeq = 0;
  const sepKey = () => `disc-${++sepSeq}`;
  let server = null;
  let saving = false;
  let coverBusy = false;
  let showMissing = false;
  let versionOf = null;
  let editingTrack = null;

  const ref = (a) => ({ id: String(a.id), name: a.name, picture_url: a.picture_url || null });

  function rowFrom(tr) {
    return {
      key: tr.id,
      id: tr.id,
      title: tr.title,
      durationMs: tr.duration_ms,
      explicit: !!tr.explicit,
      artists: tr.artists ? tr.artists.map(ref) : null,
      other: !!tr.other,
      disc: tr.disc || 1,
      state: 'done',
      progress: 1,
      error: '',
      open: false,
      busy: false,
    };
  }

  const trackBody = (r, disc) =>
    r.other
      ? { id: r.id, disc }
      : { id: r.id, title: r.title.trim(), artists: r.artists ? r.artists.map((a) => a.id) : null, explicit: r.explicit, disc };

  const formOf = (f, skip = () => false) =>
    JSON.stringify({
      title: f.title.trim(),
      artists: f.artists.map((a) => a.id),
      record_type: f.recordType,
      release_date: f.releaseDate,
      version_of: f.versionOf ? String(f.versionOf.id) : '',
      tracks: discsOf(f.rows)
        .filter(({ row }) => row.id && !skip(row))
        .map(({ row, disc }) => trackBody(row, disc)),
    });

  function take(st, start) {
    const before = JSON.parse(start);
    const justIn = (r) => !!r.id && !r.other && !before.tracks.some((tr) => tr.id === r.id);
    const unchanged = unchangedSince(start, formOf({ title, artists, recordType, releaseDate, versionOf, rows }, justIn));
    const saved = st.tracks.map(rowFrom);
    server = {
      title: st.title,
      artists: st.artists.map((a) => String(a.id)),
      record_type: st.record_type || recordTypeFor(saved),
      release_date: st.release_date || '',
      version_of: st.version_of ? String(st.version_of.id) : '',
      tracks: saved.map((r) => trackBody(r, r.disc)),
    };
    coverUrl = st.cover_url || '';
    draft = st.draft;
    owner = st.owner || '';
    if (unchanged('title')) title = typedText(title, st.title);
    if (unchanged('artists')) artists = st.artists.map(ref);
    if (unchanged('release_date')) releaseDate = server.release_date;
    if (unchanged('version_of')) versionOf = st.version_of || null;
    if (unchanged('tracks')) rows = renewRows(rows, saved, { justIn, sepKey });
    if (unchanged('record_type')) {
      recordType = server.record_type;
      recordTouched = recordTouched && typeIsChosen(recordType, rows);
    }
  }

  $: trackRows = rows.filter((r) => !r.sep);
  $: if (!loading && !recordTouched) recordType = recordTypeFor(trackRows);

  $: current = formOf({ title, artists, recordType, releaseDate, versionOf, rows });
  $: lyricsDirty = rows.some((r) => r.lyrics !== undefined && r.lyrics !== r.lyricsInitial);
  $: dirty = !!server && (current !== JSON.stringify(server) || lyricsDirty);
  $: uploading = trackRows.some((r) => !r.id && r.state !== 'error');
  $: problems = missingForPublish({ title, artists, recordType, releaseDate, rows: trackRows });
  $: shownMissing = showMissing ? problems : [];
  $: if (showMissing && !problems.length) showMissing = false;
  $: setRouteTitle(`releaseEdit:${id}`, title.trim() || $t('upload.untitled'));

  function uploaded(row, { track, tags, cover_url }) {
    const fresh = rowFrom(track);
    finishRow(row, fresh);
    rows = withoutTwin(rows, row);
    server.tracks = withLast(server.tracks, trackBody(fresh, fresh.disc));
    server = server;
    const pre = prefillFromTags({ title, artists }, tags, touched);
    if (pre.title) title = pre.title;
    if (pre.releaseDate) {
      releaseDate = pre.releaseDate;
      touched.releaseDate = true;
    }
    if (pre.artistQuery && !artistQuery && !artists.length) artistQuery = pre.artistQuery;
    if (cover_url && !coverUrl) {
      coverUrl = cover_url;
      coverFromFile = true;
    }
  }

  async function removeRow(row) {
    const rest = trackRows.filter((r) => r !== row);
    if (!draft && rest.length && !server.tracks.some((tr) => tr.id !== row.id)) return toast($t('upload.saveFirst'));
    if (!confirm($t('upload.deleteTrackConfirm', { title: row.title }))) return;
    try {
      await api.deleteUploadTrack(row.id);
      rows = rows.filter((r) => r !== row);
      server.tracks = server.tracks.filter((tr) => tr.id !== row.id);
      server = server;
      clearPageCaches();
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  const uploadItem = (item, onProgress, signal) =>
    item.video ? api.addReleaseYouTube(id, item.video, { signal }) : api.addReleaseAudio(id, item.file, { onProgress, signal });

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

  async function setCover(file) {
    coverBusy = true;
    try {
      const blob = await toSquareJpeg(file);
      const res = await api.uploadReleaseCover(id, blob);
      coverUrl = res.cover_url;
      coverFromFile = false;
      clearPageCaches();
    } catch (e) {
      toast(e.message === 'image too large' ? $t('upload.coverTooBig') : e.message, 'error');
    } finally {
      coverBusy = false;
    }
  }

  async function removeCover() {
    if (!confirm($t(draft ? 'upload.removeCoverConfirm' : 'upload.removeCoverConfirmLive'))) return;
    coverBusy = true;
    try {
      const res = await api.deleteReleaseCover(id);
      coverUrl = res.cover_url || '';
      coverFromFile = false;
      clearPageCaches();
      toast($t('upload.coverRemoved'));
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      coverBusy = false;
    }
  }

  function body(published) {
    const b = JSON.parse(current);
    if (published !== undefined) b.published = published;
    return b;
  }

  async function save(published) {
    if (published && problems.length) {
      showMissing = true;
      return;
    }
    saving = true;
    try {
      await saveTypedLyrics(rows, api.saveTrackLyrics);
      const created = await createNewArtists(() => [artists, ...rows.map((r) => r.artists)], api.createArtist, madeArtists);
      artists = created(artists);
      for (const r of rows) r.artists = created(r.artists);
      rows = rows;
      await tick();
      const start = current;
      take(await api.saveRelease(id, body(published)), start);
      clearPageCaches();
      if (published === true) {
        toast($t('upload.published'));
        await tick();
        navigate(paths.album(id));
      } else toast($t(published === false ? 'upload.unpublished' : 'upload.saved'));
    } catch (e) {
      if (e.data?.missing?.length) showMissing = true;
      else toast(e.message, 'error');
    } finally {
      saving = false;
    }
  }

  async function deleteRelease() {
    if (!confirm($t('upload.deleteConfirm', { title: title.trim() || $t('upload.untitled') }))) return;
    try {
      await api.deleteRelease(id);
      unguard();
      clearPageCaches();
      toast($t('upload.deleted'));
      navigate(paths.uploads(), { replace: true });
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  function moreMenu(e) {
    openMenu(e, [
      ...(!draft ? [{ label: $t('upload.openRelease'), icon: ExternalLink, href: paths.album(id) }] : []),
      ...(!draft ? [{ label: $t('upload.unpublish'), icon: EyeOff, onClick: () => save(false) }] : []),
      { label: $t('upload.deleteRelease'), icon: Trash2, danger: true, onClick: deleteRelease },
    ]);
  }

  const unguard = guardLeave(() => !(dirty || uploading) || confirm($t('upload.leaveConfirm')));
  function beforeUnload(e) {
    if (dirty || uploading) e.preventDefault();
  }

  onMount(async () => {
    try {
      const release = await api.getRelease(id);
      take(release, current);
      recordTouched = typeIsChosen(recordType, rows);
      touched.releaseDate = dateIsChosen(release);
    } catch (e) {
      error = e.status === 404 ? $t('upload.notFound') : e.message;
    } finally {
      loading = false;
    }
  });
  onDestroy(unguard);

  $: totalSec = trackRows.reduce((sum, r) => sum + (r.id ? r.durationMs || 0 : 0), 0) / 1000;
  $: kindLine = [recordTypeLabel(recordType, $lang), year(releaseDate)].filter(Boolean).join(' • ');

  const missingText = (codes) => codes.map((c) => $t(`upload.missing.${c}`)).join(', ');
  $: bad = (code) => shownMissing.includes(code);
  $: hasSummary = !!(title.trim() || artists.length || trackRows.length);
</script>

<svelte:window on:beforeunload={beforeUnload} />

<EditShell backHref={paths.uploads()} backLabel={$t('upload.title')} title={title.trim() || $t('upload.untitled')} legend={$t('upload.legend')} {loading} {error}>
  <svelte:fragment slot="chips">
    <span class="chip" class:live={!draft}>{$t(draft ? 'upload.draftNote' : 'upload.liveNote')}</span>
    {#if owner}<span class="chip">{$t('upload.by', { name: owner })}</span>{/if}
  </svelte:fragment>

  <svelte:fragment slot="side">
    <ReleaseSide
      {coverUrl}
      busy={coverBusy}
      placeholderFor={id}
      optional
      hint={$t(coverFromFile ? 'upload.coverFromFile' : coverUrl ? 'upload.coverHint' : 'upload.coverPlaceholder')}
      {kindLine}
      title={hasSummary ? title.trim() || $t('upload.untitled') : ''}
      artists={hasSummary ? artists.map((a) => a.name).join(', ') : ''}
      meta={`${tracksCount(trackRows.filter((r) => r.id).length, $lang)}${totalSec ? `, ${longDuration(totalSec, $lang)}` : ''}`}
      removeLabel={$t('upload.removeCover')}
      on:file={(e) => setCover(e.detail)}
      on:remove={removeCover}
    />
  </svelte:fragment>

  <ReleaseDetails
    bind:title
    bind:artists
    bind:artistQuery
    bind:recordType
    bind:releaseDate
    required
    typeAuto={!recordTouched}
    invalid={shownMissing}
    on:title={() => (touched.title = true)}
    on:date={() => (touched.releaseDate = true)}
    on:type={() => (recordTouched = true)}
  />

  <section class="card">
    <h2>{$t('upload.tracks')} <b class="req">*</b>{#if trackRows.length}<span class="count">{trackRows.length}</span>{/if}</h2>
    <TrackRows
      bind:rows
      albumId={id}
      upload={uploadItem}
      releaseArtists={artists}
      invalid={bad('tracks')}
      invalidTitles={bad('track_titles')}
      on:uploaded={(e) => uploaded(e.detail.row, e.detail.result)}
      on:remove={(e) => removeRow(e.detail)}
      on:edit={(e) => (editingTrack = e.detail.id)}
    />
  </section>

  <VersionField bind:versionOf selfId={id} hint={$t('upload.versionHint')} />

  <svelte:fragment slot="bar">
    <p class="status" class:warn={shownMissing.length}>
      {#if shownMissing.length}
        {$t('upload.missingPrefix', { list: missingText(shownMissing) })}
      {:else if uploading}
        {$t('upload.uploadingFiles')}
      {:else if dirty}
        {$t('upload.unsaved')}
      {:else}
        {$t(draft ? 'upload.savedDraft' : 'upload.savedLive')}
      {/if}
    </p>
    <div class="buttons">
      <button type="button" class="icon-btn" title={$t('menu.more')} aria-label={$t('menu.more')} disabled={saving} on:click={moreMenu}><Ellipsis size={22} /></button>
      <button type="button" class="pill outline lg" disabled={!dirty || saving} on:click={() => save()}>
        {#if saving}<LoaderCircle class="spin" size={16} />{/if}{$t('upload.save')}
      </button>
      {#if draft}
        <button type="button" class="pill primary lg" disabled={saving} on:click={() => save(true)}>{$t('upload.publish')}</button>
      {/if}
    </div>
  </svelte:fragment>
</EditShell>

{#if editingTrack}
  {#await import('../EditDialog.svelte') then m}
    <svelte:component this={m.default} kind="track" deezerId={editingTrack} albumId={id} inEditor on:close={() => (editingTrack = null)} on:saved={() => trackSaved(editingTrack)} />
  {/await}
{/if}
