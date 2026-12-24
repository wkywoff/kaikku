<script>
  import { api } from '../api.js';
  import { player, isPlaying as playerPlaying, nowPlaying } from '../stores/player.js';
  import { navStore, navigate, paths, link } from '../stores/nav.js';
  import { lang } from '../stores/settings.js';
  import { t } from '../i18n.js';
  import { pageTint } from '../stores/theme.js';
  import { setRouteTitle } from '../stores/title.js';
  import { libraryState, refresh, playRows, isCurrentRow } from '../library.js';
  import { rowFromDeezerTrack } from '../rows.js';
  import { isOut, longDuration, recordTypeLabel, tracksCount, upcomingDate, upcomingDay } from '../format.js';
  import Hero from '../components/Hero.svelte';
  import HeroActions from '../components/HeroActions.svelte';
  import PlayButton from '../components/PlayButton.svelte';
  import TrackList from '../components/TrackList.svelte';
  import CoverLightbox from '../components/CoverLightbox.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ReleaseFooter from '../components/ReleaseFooter.svelte';
  import MoreAlbums from '../components/MoreAlbums.svelte';
  import Skeleton from '../components/Skeleton.svelte';

  const tint = pageTint();

  let album = null;
  let artist = null;
  let rows = [];
  let error = '';
  let showCover = false;

  $: id = $navStore.id;
  $: load(id);

  async function load(artistId) {
    error = '';
    if (artist?.id !== artistId) album = null;
    try {
      const data = await api.upcomingRelease(artistId);
      if (artistId !== $navStore.id) return;
      if (data.album_id) return navigate(paths.album(data.album_id), { replace: true });
      artist = data.artist;
      rows = data.tracks.map((tr) => ({ ...rowFromDeezerTrack(tr), pending: !tr.id }));
      album = data.upcoming;
      tint.from(album.cover_url);
      refresh(rows.map((r) => r.deezerId));
    } catch (e) {
      if (artistId === $navStore.id) error = e.message;
    }
  }

  $: if (album) setRouteTitle(`upcoming:${id}`, `${album.title} – ${artist.name}`);
  $: out = !!album && isOut(album);
  $: totalSec = rows.every((r) => r.durationMs) ? rows.reduce((sum, r) => sum + r.durationMs / 1000, 0) : 0;
  $: length = [tracksCount(rows.length, $lang), totalSec && longDuration(totalSec, $lang)].filter(Boolean).join(', ');
  $: playable = rows.some((r) => !r.pending);
  $: playingHere = rows.some((r) => isCurrentRow(r, $nowPlaying, $libraryState));

  function onPlay() {
    if (playingHere) return player.toggle();
    playRows(rows, null);
  }
</script>

{#if error}
  <p class="error-text page-pad">{error}</p>
{:else if album}
  <div class="page-pad">
    <Hero
      image={album.cover_url}
      kind={`${recordTypeLabel(album.record_type, $lang)} • ${$t(out ? 'upcoming.out' : 'upcoming.soon')}`}
      title={album.title}
      zoomLabel={$t('album.showCover')}
      on:zoom={() => (showCover = true)}
    >
      <svelte:fragment slot="meta">
        <a class="artist" href={paths.artist(artist.id)} use:link>{artist.name}</a>
        <span class="dot">•</span><span>{out ? $t('upcoming.waiting') : $t('upcoming.on', { time: upcomingDate(album, $lang) })}</span>
        {#if rows.length}<span class="dot">•</span><span class="muted-meta">{length}</span>{/if}
      </svelte:fragment>
    </Hero>
  </div>

  {#if playable}
    <HeroActions>
      <PlayButton size={56} playing={playingHere && $playerPlaying} label={playingHere && $playerPlaying ? $t('player.pause') : $t('player.play')} on:click={onPlay} />
    </HeroActions>
  {/if}

  <div class="page-pad sections">
    <div>
      {#if rows.length}
        <TrackList {rows} on:changed={() => load(id)} />
      {:else}
        <EmptyState title={$t('upcoming.noTracks')} />
      {/if}
      <ReleaseFooter date={upcomingDay(album)} label={album.label} copyright={album.copyright} />
    </div>
    <MoreAlbums {artist} />
  </div>

  {#if showCover && album.cover_url}
    <CoverLightbox src={album.cover_url} alt={album.title} on:close={() => (showCover = false)} />
  {/if}
{:else}
  <div class="page-pad"><Skeleton kind="hero" /></div>
{/if}

<style>
  .artist {
    font-weight: 700;
  }
  @media (hover: hover) {
    .artist:hover {
      text-decoration: underline;
    }
  }
  .dot {
    margin: 0 4px;
  }
  .muted-meta {
    color: rgba(255, 255, 255, 0.7);
  }
</style>
