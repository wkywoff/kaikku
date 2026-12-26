<script context="module">
  import { LRU } from '../lru.js';
  const cache = new LRU(30);
</script>

<script>
  import { onDestroy } from 'svelte';
  import { sized } from '../imageproxy.js';
  import { api } from '../api.js';
  import { fillInLater } from '../albumLater.js';
  import { isGone, loadError } from '../loadError.js';
  import { player, isPlaying as playerPlaying, shuffleOn } from '../stores/player.js';
  import { navStore, paths, link } from '../stores/nav.js';
  import { lang } from '../stores/settings.js';
  import { t } from '../i18n.js';
  import { pageTint } from '../stores/theme.js';
  import { playRows, playingContext, isContext, queueRows } from '../library.js';
  import { openMenu } from '../stores/contextMenu.js';
  import { toast } from '../stores/toast.js';
  import { shareItem } from '../share.js';
  import { savedAlbumIds, toggleSaveAlbum } from '../stores/collection.js';
  import { rowsOfAlbum } from '../rows.js';
  import { recordTypeLabel, tracksCount, longDuration, year } from '../format.js';
  import Hero from '../components/Hero.svelte';
  import HeroActions from '../components/HeroActions.svelte';
  import Skeleton from '../components/Skeleton.svelte';
  import PlayButton from '../components/PlayButton.svelte';
  import TrackList from '../components/TrackList.svelte';
  import CoverLightbox from '../components/CoverLightbox.svelte';
  import ReleaseFooter from '../components/ReleaseFooter.svelte';
  import MoreAlbums from '../components/MoreAlbums.svelte';
  import AlbumVersions from '../components/AlbumVersions.svelte';
  import { setRouteTitle } from '../stores/title.js';
  import { canEdit } from '../stores/me.js';
  import { isLocalId } from '../links.js';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Shuffle from '@lucide/svelte/icons/shuffle';
  import CirclePlus from '@lucide/svelte/icons/circle-plus';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import UserRound from '@lucide/svelte/icons/user-round';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import ListEnd from '@lucide/svelte/icons/list-end';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import Eye from '@lucide/svelte/icons/eye';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';

  const tint = pageTint();

  let album = null;
  let rows = [];
  let loading = true;
  let error = '';
  let showCover = false;

  function reload() {
    cache.delete($navStore.id);
    load($navStore.id);
  }

  $: load($navStore.id);

  let seq = 0;
  onDestroy(() => seq++);
  async function load(id) {
    const my = ++seq;
    error = '';
    const cached = cache.get(id);
    if (cached) apply(cached);
    else {
      album = null;
      rows = [];
    }
    loading = !cached;
    try {
      const data = await loadDeezer(id);
      cache.set(id, data);
      if (my !== seq) return;
      apply(data);
      fillInLater(data.album.deezerId, data, { stillOpen: () => my === seq, apply: (later) => show(id, later) });
    } catch (e) {
      if (isGone(e)) cache.delete(id);
      if (my === seq) error = loadError(e, cached);
    } finally {
      if (my === seq) loading = false;
    }
  }

  async function loadDeezer(id) {
    const answer = await api.discoverAlbum(id);
    const { album: a, versions, draft, editable, gone, spotify_pending, names_pending, saved_as } = answer;
    const contributors = a.contributors?.length ? a.contributors : [{ id: a.artist_id, name: a.artist_name }];
    return {
      album: {
        deezerId: a.id,
        openedAs: id,
        savedAs: saved_as || [],
        libraryId: a.library_id || null,
        title: a.title,
        type: a.record_type,
        coverUrl: a.cover_url,
        artists: contributors.map((c) => ({ id: c.id, name: c.name, href: paths.artist(c.id), picture: c.picture_url || null })),
        releaseDate: a.release_date,
        label: a.label,
        copyright: a.copyright || [],
        href: paths.album(a.id),
        hidden: !!a.hidden,
        explicit: !!a.explicit,
        versions: versions || [],
        own: isLocalId(a.id),
        draft: !!draft,
        editable: !!editable,
        gone: !!gone,
      },
      rows: rowsOfAlbum(answer),
      pending: { names: !!names_pending, numbers: !!spotify_pending },
    };
  }

  function show(id, data) {
    cache.set(id, data);
    apply(data);
  }

  function apply(data) {
    album = data.album;
    rows = data.rows;
    tint.from(album.coverUrl);
  }

  $: idsHere = album ? [album.openedAs, album.deezerId, ...album.savedAs] : [$navStore.id];
  $: savedAs = idsHere.find((id) => $savedAlbumIds.has(id));
  $: saved = !!savedAs;

  $: if (album) {
    const type = recordTypeLabel(album.type, $lang);
    setRouteTitle(`${$navStore.view}:${$navStore.id}`, $t('title.album', {
      title: album.title,
      type: $lang === 'ru' ? type.toLowerCase() : type,
      artists: album.artists.map((a) => a.name).join(', '),
    }));
  }
  $: totalSec = rows.reduce((s, r) => s + (r.durationMs || 0) / 1000, 0);

  $: playingHere = idsHere.some((id) => isContext($playingContext, 'album', id));

  $: context = { kind: 'album', id: savedAs || album?.deezerId || $navStore.id, title: album?.title };

  $: unavailable = !!album?.hidden && !$canEdit;

  function onPlay() {
    if (unavailable) return;
    if (playingHere) return player.toggle();
    if (rows.length) playRows(rows, null, context);
  }

  function moreMenu(e) {
    const items = [
      {
        label: $t('menu.addToQueue'),
        icon: ListEnd,
        onClick: () => {
          queueRows(rows);
          toast($t('menu.queued'));
        },
      },
      shareItem(album.href, album.title),
      ...($canEdit && album.deezerId && !album.own
        ? [
            { separator: true },
            {
              label: $t(album.hidden ? 'admin.showRelease' : 'admin.hideRelease'),
              icon: album.hidden ? Eye : EyeOff,
              onClick: toggleHidden,
            },
            { label: $t('admin.refreshRelease'), icon: RefreshCw, onClick: refreshFromDeezer },
          ]
        : []),
    ];
    openMenu(e, items, { title: album.title, subtitle: album.artists.map((a) => a.name).join(', '), image: album.coverUrl });
  }

  async function refreshFromDeezer() {
    try {
      await api.refreshAlbum(album.deezerId);
      reload();
      toast($t('admin.releaseRefreshed'));
    } catch (e) {
      toast(e.message);
    }
  }

  async function toggleHidden() {
    try {
      const { hidden } = await api.setAlbumHidden(album.deezerId, !album.hidden);
      toast($t(hidden ? 'admin.releaseHidden' : 'admin.releaseShown'));
      reload();
    } catch (e) {
      toast(e.message);
    }
  }
</script>

{#if error}
  <p class="error-text page-pad">{error}</p>
{:else if album}
  <div class="page-pad">
    <Hero image={album.coverUrl} kind={recordTypeLabel(album.type, $lang)} title={album.title} hidden={album.hidden} zoomLabel={$t('album.showCover')} on:zoom={() => (showCover = true)}>
      <svelte:fragment slot="meta">
        {#each album.artists as a, i (i)}
          {#if i > 0}<span class="dot">•</span>{/if}
          <a class="artist" href={a.href} use:link>
            {#if a.picture}<img class="avatar" src={sized(a.picture, 64)} alt="" />{:else}<span class="avatar ph"><UserRound size={14} /></span>{/if}
            <span>{a.name}</span>
          </a>
        {/each}
        {#if year(album.releaseDate)}<span class="dot">•</span><span>{year(album.releaseDate)}</span>{/if}
        <span class="dot">•</span><span class="muted-meta">{tracksCount(rows.length, $lang)}, {longDuration(totalSec, $lang)}</span>
      </svelte:fragment>
    </Hero>
  </div>

  {#if album.draft}
    <div class="note page-pad">
      <span class="chip">{$t('upload.draftNote')}</span>
      {#if album.editable}<a href={paths.releaseEdit(album.deezerId)} use:link>{$t('upload.continue')}</a>{/if}
    </div>
  {/if}
  {#if album.gone}
    <div class="note page-pad">{$t('album.gone')}</div>
  {/if}

  <HeroActions>
    <PlayButton size={56} playing={playingHere && $playerPlaying} disabled={unavailable} on:click={onPlay}
      label={playingHere && $playerPlaying ? $t('player.pause') : $t('player.play')} />
    <button class="icon-btn big" class:on={$shuffleOn} title={$t('player.shuffle')} aria-pressed={$shuffleOn} on:click={() => player.toggleShuffle()}>
      <Shuffle size={28} />
    </button>
    {#if album.deezerId}
      <button class="icon-btn big save" class:saved title={$t(saved ? 'album.unsave' : 'album.save')} aria-label={$t(saved ? 'album.unsave' : 'album.save')} aria-pressed={saved} on:click={() => toggleSaveAlbum(album.deezerId, idsHere)}>
        {#if saved}<CircleCheck size={32} />{:else}<CirclePlus size={32} />{/if}
      </button>
    {/if}
    {#if album.deezerId && (album.own ? album.editable : $canEdit && !album.gone)}
      <a class="icon-btn" href={paths.releaseEdit(album.deezerId)} use:link title={$t('upload.editRelease')} aria-label={$t('upload.editRelease')}>
        <Pencil size={22} />
      </a>
    {/if}
    {#if rows.length}
      <button class="icon-btn" title={$t('menu.more')} aria-label={$t('menu.moreFor', { title: album.title })} on:click={moreMenu}>
        <Ellipsis size={24} />
      </button>
    {/if}
  </HeroActions>

  <div class="page-pad sections">
    <div>
      <TrackList
        {rows}
        {context}
        releaseId={album.gone ? null : album.deezerId}
        showPlays={!album.own || rows.some((r) => r.plays > 0)}
        highlight={$navStore.track || null}
        ownEditable={!!(album.own && album.editable)}
        on:changed={reload}
      />
      <ReleaseFooter date={album.releaseDate} label={album.label} copyright={album.copyright} />
    </div>
    {#if album.versions?.length}
      <AlbumVersions versions={album.versions} explicit={album.explicit} />
    {/if}
    {#if album.deezerId}
      {#each album.artists.filter((a) => a.id) as a (a.id)}
        <MoreAlbums artist={a} excludeId={album.deezerId} />
      {/each}
    {/if}
  </div>

  {#if showCover && album.coverUrl}
    <CoverLightbox src={album.coverUrl} alt={album.title} on:close={() => (showCover = false)} />
  {/if}
{:else if loading}
  <div class="page-pad"><Skeleton kind="hero" /></div>
{/if}

<style>
  .artist {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-weight: 700;
  }
  @media (hover: hover) {
    .artist:hover span {
      text-decoration: underline;
    }
  }
  .avatar {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    object-fit: cover;
    flex-shrink: 0;
  }
  .avatar.ph {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-press);
    color: var(--text-dim);
  }
  .dot {
    margin: 0 4px;
  }
  .muted-meta {
    color: rgba(255, 255, 255, 0.7);
  }
  .note {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    margin-top: 16px;
    font-size: 14px;
    color: var(--text-dim);
  }
  .note a {
    font-weight: 700;
    color: var(--text);
    text-decoration: underline;
  }
  .save.saved {
    color: var(--ok);
  }
</style>
