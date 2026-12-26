<script>
  import { sized } from '../imageproxy.js';
  import { swipeTrack } from '../swipe.js';
  import { onMount, createEventDispatcher } from 'svelte';
  import { fly } from 'svelte/transition';
  import { appleTouch } from '../platform.js';
  import { player, formatTime, isPlaying } from '../stores/player.js';
  import { settings } from '../stores/settings.js';
  import { link, backCloses, reopening, reopensOnForward, afterHistorySettles } from '../stores/nav.js';
  import { marquee } from '../marquee.js';
  import { createDockTap } from '../dockTap.js';
  import { t } from '../i18n.js';
  import PlayButton from './PlayButton.svelte';
  import ArtistLinks from './ArtistLinks.svelte';
  import Slider from './Slider.svelte';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import Minimize2 from '@lucide/svelte/icons/minimize-2';
  import Shuffle from '@lucide/svelte/icons/shuffle';
  import Repeat from '@lucide/svelte/icons/repeat';
  import Repeat1 from '@lucide/svelte/icons/repeat-1';
  import ListMusic from '@lucide/svelte/icons/list-music';
  import Disc3 from '@lucide/svelte/icons/disc-3';
  import EllipsisVertical from '@lucide/svelte/icons/ellipsis-vertical';
  import Moon from '@lucide/svelte/icons/moon';
  import { sleepMenuItems, sleepLabel } from '../sleepMenu.js';
  import LikeButton from './LikeButton.svelte';
  import MeshBackground from './MeshBackground.svelte';
  import LyricsView from './LyricsView.svelte';
  import QueueView from './QueueView.svelte';
  import { lyricsOpen } from '../stores/lyrics.js';
  import { openMenu, contextMenu } from '../stores/contextMenu.js';
  import { escapeCloses } from '../playerEscape.js';
  import { get } from 'svelte/store';
  import { trackMenuItems, trackMenuHeader } from '../trackMenu.js';
  import { rowFromEntry } from '../library.js';
  import { focusTrap } from '../focusTrap.js';

  const smoothTime = player.smoothTime;

  export let browserFullscreen = false;

  const dispatch = createEventDispatcher();

  $: s = $player;
  const PEEK_GAP = 24;
  $: nextEntry =
    s.index + 1 < s.queue.length ? s.queue[s.index + 1] : s.repeat !== 'off' && s.queue.length > 1 ? s.queue[0] : null;
  $: prevEntry = s.index > 0 ? s.queue[s.index - 1] : s.repeat !== 'off' && s.queue.length > 1 ? s.queue[s.queue.length - 1] : null;
  $: track = s.queue[s.index];

  let releasePlayerBack = () => {};
  let leaving = false;
  function leaveHistoryThen(hide) {
    if (leaving) return;
    leaving = true;
    const releaseQueue = releaseQueueBack;
    releaseQueueBack = null;
    releaseQueue?.();
    releasePlayerBack();
    afterHistorySettles(hide);
  }
  function close() {
    leaveHistoryThen(() => dispatch('close'));
  }

  let closedByBack = false;
  function closeOnBack() {
    releasePlayerBack = backCloses(() => {
      closedByBack = true;
      close();
    }, 'player');
  }
  function onIntroStart(e) {
    if (!leaving) return;
    leaving = closedByBack = false;
    e.currentTarget.style.transition = 'none';
    e.currentTarget.style.transform = '';
    closeOnBack();
    syncQueueBack(showQueue);
  }
  const reopened = reopening('player');
  const flyIn = (node) => (reopened && appleTouch ? { duration: 0 } : fly(node, { y: 40, duration: 220 }));
  const flyOut = (node) => (closedByBack && appleTouch ? { duration: 0 } : fly(node, { y: 40, duration: 220 }));

  let showQueue = false;
  $: lyricsShown = $lyricsOpen && !showQueue;
  $: side = lyricsShown || showQueue;
  function backToCover() {
    showQueue = false;
    lyricsOpen.set(false);
  }
  function toggleLyrics() {
    if (showQueue) {
      showQueue = false;
      lyricsOpen.set(true);
    } else lyricsOpen.update((on) => !on);
  }
  let releaseQueueBack = null;
  $: syncQueueBack(showQueue);
  function syncQueueBack(on) {
    if (on && !releaseQueueBack) {
      releaseQueueBack = backCloses(() => {
        releaseQueueBack = null;
        showQueue = false;
      }, 'queue');
    } else if (!on && releaseQueueBack) {
      const release = releaseQueueBack;
      releaseQueueBack = null;
      release();
    }
  }

  function openMore(e) {
    const row = rowFromEntry(track);
    openMenu(
      e,
      [
        ...trackMenuItems(row),
        { separator: true },
        { label: sleepLabel(s.sleep, $t), icon: Moon, submenu: sleepMenuItems().filter((i) => !i.heading) },
      ],
      trackMenuHeader(row),
    );
  }

  const CLOSE_AT = 110;
  let dragging = false;
  function swipeDown(node) {
    let start = null;
    let dy = 0;
    let frame = 0;
    const apply = () => {
      frame = 0;
      node.style.transform = dy ? `translate3d(0, ${dy}px, 0)` : '';
    };
    const onStart = (e) => {
      if (e.touches.length !== 1 || node.querySelector('.now-playing')?.scrollTop > 0) return;
      if (e.target instanceof Element && e.target.closest('input, .slider, [role=slider], .lyrics, .queue-view .list')) return;
      start = { x: e.touches[0].clientX, y: e.touches[0].clientY, t: e.timeStamp, axis: null };
      dy = 0;
      node.style.transition = 'none';
    };
    const AXIS_LOCK = 8;
    const onMove = (e) => {
      if (!start) return;
      const t = e.touches[0];
      if (!start.axis) {
        const ax = Math.abs(t.clientX - start.x);
        const ay = Math.abs(t.clientY - start.y);
        if (Math.max(ax, ay) < AXIS_LOCK) {
          if (t.clientY > start.y) e.preventDefault();
          return;
        }
        start.axis = ax > ay ? 'x' : 'y';
      }
      if (start.axis === 'x') {
        start = null;
        dy = 0;
        dragging = false;
        cancelAnimationFrame(frame);
        frame = 0;
        node.style.transform = '';
        return;
      }
      dy = Math.max(0, t.clientY - start.y);
      if (dy > 0) {
        e.preventDefault();
        dragging = true;
      }
      if (!frame) frame = requestAnimationFrame(apply);
    };
    const onEnd = (e) => {
      if (!start) return;
      const fast = dy > 40 && dy / Math.max(1, e.timeStamp - start.t) > 0.6;
      start = null;
      dragging = false;
      cancelAnimationFrame(frame);
      frame = 0;
      node.style.transition = 'transform 0.22s ease-out';
      if (dy > CLOSE_AT || fast) {
        leaveHistoryThen(() => {
          node.style.transform = 'translate3d(0, 100%, 0)';
          setTimeout(() => dispatch('close'), 200);
        });
      } else {
        node.style.transform = '';
      }
    };
    node.addEventListener('touchstart', onStart, { passive: true });
    node.addEventListener('touchmove', onMove, { passive: false });
    node.addEventListener('touchend', onEnd);
    node.addEventListener('touchcancel', onEnd);
    const root = document.documentElement;
    const before = root.style.overscrollBehaviorY;
    root.style.overscrollBehaviorY = 'none';
    return {
      destroy() {
        node.removeEventListener('touchstart', onStart);
        node.removeEventListener('touchmove', onMove);
        node.removeEventListener('touchend', onEnd);
        node.removeEventListener('touchcancel', onEnd);
        root.style.overscrollBehaviorY = before;
      },
    };
  }

  const DOCK_IDLE = 3000;
  const SCROLL_STARTS = ['wheel', 'pointercancel'];
  const narrow = matchMedia('(max-width: 900px)');
  let dock;
  let dockH = 0;
  let dockHidden = false;
  let dockTimer = 0;
  const dockTap = createDockTap(() => dock);
  function wake(e) {
    if (!dockTap.wakes(e, dockHidden)) return;
    dockHidden = false;
    clearTimeout(dockTimer);
    if (lyricsShown && $isPlaying && narrow.matches) {
      dockTimer = setTimeout(() => (dockHidden = !get(contextMenu)), DOCK_IDLE);
    }
  }
  $: (lyricsShown, $isPlaying, wake());
  const onClickCapture = (e) => dockTap.click(e);

  const IDLE_AFTER = 3500;
  const IDLE_EDGE = 48;
  const IDLE_THUMB = 88;
  const IDLE_THUMB_GAP = 20;
  const IDLE_TEXT_GAP = 40;
  const IDLE_FADE_MS = 600;
  const TITLE_SWAP_MS = 220;
  const IDLE_LINE_INSET = 8;
  const IDLE_LYRICS_SHARE = 0.8;
  const IDLE_LYRICS_GROW = 0.76;
  const LYRICS_ACTIVE_AT = 0.22;
  const IDLE_RETRY_MS = 400;
  const COVER_VH = 0.56;
  const COVER_VW = 0.42;
  const COVER_TITLE = { min: 24, vw: 0.03, max: 40 };
  const mouseDesktop = matchMedia('(hover: hover) and (pointer: fine) and (min-width: 901px)');
  let npEl;
  let artEl;
  let metaEl;
  let lyricsEl;
  let idle = false;
  let idleTimer = 0;
  let wideTimer = 0;
  let metaWide = false;
  let titleHidden = false;
  let swapTimer = 0;
  let artShift = { x: 0, y: 0, s: 1 };
  let metaShift = { x: 0, y: 0, w: 0, s: 1 };
  let lyricsBox = { x: 0, y: 0, w: 0, h: 0 };
  const STILL = { x: 0, y: 0, s: 1 };
  let lyricsMorph = { grow: STILL, shrink: STILL };
  const MORPHS = { 'np-lyrics-grow': 'grow', 'np-lyrics-shrink': 'shrink' };
  function settleMorph(e) {
    const done = MORPHS[e.animationName];
    if (done) lyricsMorph = { ...lyricsMorph, [done]: STILL };
  }
  $: idleMode = $settings.idleMode;
  let lyricsState = 'loading';
  let idleLayout = null;
  let wideDue = false;
  let pendingSwap = null;
  let metaNaturalWidth = 0;
  $: wantedLayout = idleLayoutFor(lyricsShown, lyricsState, idleMode);
  $: canIdle = !!track && !showQueue && !$contextMenu && idleMode !== 'off' && wantedLayout !== null;
  $: (canIdle, restartIdle());
  $: if (idle) followLayout(wantedLayout);

  function idleLayoutFor(lyricsOn, state, mode) {
    if (!lyricsOn || state === 'none' || state === 'error') return 'cover';
    if (state === 'loading') return 'pending';
    return mode === 'all' ? 'lyrics' : null;
  }
  function swapTitle(wide) {
    clearTimeout(swapTimer);
    titleHidden = true;
    pendingSwap = wide ? 'wide' : 'narrow';
    swapTimer = setTimeout(() => {
      metaWide = wide;
      titleHidden = false;
      pendingSwap = null;
    }, TITLE_SWAP_MS);
  }
  function restartIdle() {
    idle = false;
    wideDue = false;
    clearTimeout(idleTimer);
    clearTimeout(wideTimer);
    if (metaWide) {
      if (pendingSwap !== 'narrow') swapTitle(false);
    } else {
      clearTimeout(swapTimer);
      pendingSwap = null;
      titleHidden = false;
    }
    if (canIdle && mouseDesktop.matches) idleTimer = setTimeout(enterIdle, IDLE_AFTER);
  }
  function enterIdle() {
    if (!npEl || !artEl || !metaEl) return;
    if (wantedLayout === 'pending') {
      idleTimer = setTimeout(enterIdle, IDLE_RETRY_MS);
      return;
    }
    if (!metaWide) metaNaturalWidth = metaEl.offsetWidth;
    applyLayout(wantedLayout);
    idle = true;
    wideTimer = setTimeout(() => {
      wideDue = true;
      swapTitle(true);
    }, IDLE_FADE_MS);
  }
  function followLayout(layout) {
    if (layout === 'pending' || layout === null || layout === idleLayout) return;
    clearTimeout(swapTimer);
    titleHidden = true;
    pendingSwap = 'layout';
    swapTimer = setTimeout(() => {
      applyLayout(layout);
      if (wideDue) metaWide = true;
      titleHidden = false;
      pendingSwap = null;
    }, TITLE_SWAP_MS);
  }
  function applyLayout(layout) {
    const box = npEl.getBoundingClientRect();
    const art = restingRect(artEl);
    const meta = restingRect(metaEl);
    if (layout === 'lyrics' && lyricsEl) {
      lyricsIdleLayout(box, art, meta, restingRect(lyricsEl));
      idleLayout = 'lyrics';
    } else {
      coverIdleLayout(box, art, meta);
      idleLayout = 'cover';
    }
  }
  function restingRect(el) {
    const box = npEl.getBoundingClientRect();
    let left = box.left - npEl.scrollLeft;
    let top = box.top - npEl.scrollTop;
    for (let e = el; e && e !== npEl; e = e.offsetParent) {
      left += e.offsetLeft;
      top += e.offsetTop;
    }
    const width = el.offsetWidth;
    const height = el.offsetHeight;
    return { left, top, width, height, right: left + width, bottom: top + height };
  }
  function coverIdleLayout(box, art, meta) {
    const size = Math.min(window.innerHeight * COVER_VH, window.innerWidth * COVER_VW);
    const artLeft = box.left + (box.width - size) / 2;
    artShift = {
      x: artLeft - art.left,
      y: box.top + (box.height - size) / 2 - art.top,
      s: Math.abs(size - art.width) < 1 ? 1 : size / art.width,
    };
    const metaLeft = box.left + IDLE_EDGE;
    const s = coverTitleScale();
    const room = artLeft - IDLE_TEXT_GAP - metaLeft;
    metaShift = {
      x: metaLeft - meta.left,
      y: box.bottom - IDLE_EDGE - meta.bottom,
      w: s === 1 ? Math.max(metaNaturalWidth, room) : room / s,
      s,
    };
  }
  function coverTitleScale() {
    const coverSize = Math.min(COVER_TITLE.max, Math.max(COVER_TITLE.min, window.innerWidth * COVER_TITLE.vw));
    const size = parseFloat(getComputedStyle(metaEl.querySelector('.title')).fontSize);
    return !size || Math.abs(coverSize - size) < 0.5 ? 1 : coverSize / size;
  }
  function lyricsMorphBetween(column, page) {
    const columnActive = column.top + column.height * LYRICS_ACTIVE_AT;
    const pageActive = page.top + page.height * LYRICS_ACTIVE_AT;
    const s = IDLE_LYRICS_GROW;
    return {
      grow: { x: column.left - page.left, y: columnActive - page.top - s * page.height * LYRICS_ACTIVE_AT, s },
      shrink: { x: page.left - column.left, y: pageActive - column.top - (column.height * LYRICS_ACTIVE_AT) / s, s: 1 / s },
    };
  }
  function lyricsIdleLayout(box, art, meta, lyrics) {
    const thumbTop = box.bottom - IDLE_EDGE - IDLE_THUMB;
    artShift = { x: box.left + IDLE_EDGE - art.left, y: thumbTop - art.top, s: IDLE_THUMB / art.width };
    const metaLeft = box.left + IDLE_EDGE + IDLE_THUMB + IDLE_THUMB_GAP;
    const lyricsTop = box.top + IDLE_EDGE;
    const textMargin = metaLeft - box.left;
    const lyricsLeft = metaLeft - IDLE_LINE_INSET;
    lyricsBox = {
      x: lyricsLeft - lyrics.left,
      y: lyricsTop - lyrics.top,
      w: Math.min(box.width - 2 * textMargin, box.width * IDLE_LYRICS_SHARE) + 2 * IDLE_LINE_INSET,
      h: thumbTop - IDLE_THUMB_GAP - lyricsTop,
    };
    lyricsMorph = lyricsMorphBetween(lyrics, { left: lyricsLeft, top: lyricsTop, height: lyricsBox.h });
    metaShift = {
      x: metaLeft - meta.left,
      y: thumbTop + IDLE_THUMB / 2 - (meta.top + meta.height / 2),
      w: Math.max(metaNaturalWidth, box.left + box.width / 2 - metaLeft),
      s: 1,
    };
  }
  function onActivity(e) {
    if (e.type === 'pointermove' && (e.pointerType !== 'mouse' || (!e.movementX && !e.movementY))) return;
    restartIdle();
  }

  onMount(() => {
    closeOnBack();
    const forgetQueue = reopensOnForward('queue', () => (showQueue = true));
    window.addEventListener('pointerdown', wake, true);
    window.addEventListener('keydown', wake, true);
    window.addEventListener('click', onClickCapture, true);
    for (const type of SCROLL_STARTS) window.addEventListener(type, wake, { capture: true, passive: true });
    const activity = ['pointermove', 'pointerdown', 'keydown', 'wheel', 'resize'];
    for (const type of activity) window.addEventListener(type, onActivity, { capture: true, passive: true });
    if (browserFullscreen && document.fullscreenEnabled) {
      document.documentElement.requestFullscreen().catch(() => {});
    }
    const ignoreEscape = escapeCloses(close, { fullscreen: browserFullscreen });
    return () => {
      releaseQueueBack?.();
      releasePlayerBack();
      forgetQueue();
      clearTimeout(dockTimer);
      window.removeEventListener('pointerdown', wake, true);
      window.removeEventListener('keydown', wake, true);
      window.removeEventListener('click', onClickCapture, true);
      for (const type of SCROLL_STARTS) window.removeEventListener(type, wake, { capture: true });
      clearTimeout(idleTimer);
      clearTimeout(wideTimer);
      clearTimeout(swapTimer);
      for (const type of activity) window.removeEventListener(type, onActivity, { capture: true });
      ignoreEscape();
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
      if (!narrow.matches) lyricsOpen.set(false);
    };
  });
</script>

<div class="np-shell" class:idle class:idle-lyrics={idle && idleLayout === 'lyrics'} class:idle-cover={idle && idleLayout === 'cover'} class:meta-wide={metaWide} class:title-hidden={titleHidden} use:swipeDown use:focusTrap in:flyIn out:flyOut on:introstart={onIntroStart} role="dialog" aria-label={$t('player.nowPlaying')}>
  <MeshBackground cover={track?.coverUrl || null} animated={$settings.animatedBg && !dragging && s.isPlaying} />
  <div class="now-playing" class:dock-hidden={dockHidden} bind:this={npEl}>
    <div class="top">
      <button class="icon-btn close" on:click={close} aria-label={$t('player.minimize')} title={$t('player.minimize')}>
        <span class="chev">{#if browserFullscreen}<Minimize2 size={22} />{:else}<ChevronDown size={26} />{/if}</span>
        <span class="grabber"></span>
      </button>
    </div>

    {#if track}
      <div class="body" class:with-side={side} class:queue-mode={showQueue} style="--dock-h: {dockH}px">
        <div class="art" bind:this={artEl} style="--idle-x: {artShift.x}px; --idle-y: {artShift.y}px; --idle-s: {artShift.s}">
          <div
            class="art-slide"
            use:swipeTrack={{
              onNext: () => player.next(),
              onPrev: () => player.prev({ always: true }),
              canNext: player.canGoNext(s, $settings.autoplay),
              canPrev: !!prevEntry,
              slide: side && narrow.matches ? 0 : PEEK_GAP,
            }}
          >
            {#if prevEntry}
              <div class="peek prev" aria-hidden="true">
                {#if prevEntry.coverUrl}<img src={sized(prevEntry.coverUrl, 640)} alt="" decoding="async" />{:else}<div class="placeholder"><Disc3 size={96} /></div>{/if}
              </div>
            {/if}
            {#if track.coverUrl}<img src={sized(track.coverUrl, 640)} alt="" decoding="async" />{:else}<div class="placeholder"><Disc3 size={96} /></div>{/if}
            {#if nextEntry}
              <div class="peek next" aria-hidden="true">
                {#if nextEntry.coverUrl}<img src={sized(nextEntry.coverUrl, 640)} alt="" decoding="async" />{:else}<div class="placeholder"><Disc3 size={96} /></div>{/if}
              </div>
            {/if}
            {#if side}<button class="art-back" on:click={backToCover} aria-label={$t('player.backToCover')}></button>{/if}
          </div>
        </div>

        <div class="panel">
          <div class="title-row">
            <div class="meta" bind:this={metaEl} style="--idle-x: {metaShift.x}px; --idle-y: {metaShift.y}px; --idle-w: {metaShift.w}px; --idle-s: {metaShift.s}">
              {#if track.albumHref}
                <a class="title" href={track.albumHref} use:link use:marquee={track.title} on:click={close} title={track.title}><span>{track.title}</span></a>
              {:else}
                <span class="title" use:marquee={track.title} title={track.title}><span>{track.title}</span></span>
              {/if}
              <span class="artist"><ArtistLinks menu artists={track.artists || [{ name: track.artist, href: track.artistHref }]} onNavigate={close} /></span>
            </div>
            <LikeButton deezerId={track.deezerId} size={28} />
            <button class="icon-btn more" class:sleeping={!!s.sleep} title={$t('menu.more')} aria-label={$t('menu.moreFor', { title: track.title })} on:click={openMore}><EllipsisVertical size={18} /></button>
          </div>

          <div class="dock" bind:this={dock} bind:clientHeight={dockH}>
            <div class="progress">
              <Slider value={$smoothTime} max={s.duration || 0} step={0.1} label={$t('player.position')} formatPeek={formatTime} exact={player.position} on:change={(e) => player.seek(e.detail)} />
              <div class="times num"><span>{formatTime(s.currentTime)}</span><span>{formatTime(s.duration)}</span></div>
            </div>

            <div class="controls">
              <button class="icon-btn dup" class:on={s.shuffle} on:click={() => player.toggleShuffle()} title={$t('player.shuffle')} aria-pressed={s.shuffle}><Shuffle size={24} /></button>
              <button class="icon-btn big" on:click={() => player.prev()} aria-label={$t('player.prev')}>
                <svg viewBox="0 0 24 24" width="30" height="30" aria-hidden="true"><path d="M6 4.5v15M19 5.1v13.8a.8.8 0 0 1-1.25.66L8.6 12.66a.8.8 0 0 1 0-1.32l9.15-6.9A.8.8 0 0 1 19 5.1z" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
              </button>
              <PlayButton variant="white" size={72} playing={s.isPlaying} loading={s.isLoading && !s.isPlaying} label={s.isPlaying ? $t('player.pause') : $t('player.play')} on:click={() => player.toggle({ cancel: true })} />
              <button class="icon-btn big" on:click={() => player.next()} disabled={!player.canGoNext(s, $settings.autoplay)} aria-label={$t('player.next')}>
                <svg viewBox="0 0 24 24" width="30" height="30" aria-hidden="true"><path d="M18 4.5v15M5 5.1v13.8a.8.8 0 0 0 1.25.66l9.15-6.9a.8.8 0 0 0 0-1.32l-9.15-6.9A.8.8 0 0 0 5 5.1z" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
              </button>
              <button class="icon-btn dup" class:on={s.repeat !== 'off'} on:click={() => player.cycleRepeat()} aria-pressed={s.repeat !== 'off'} title={$t(s.repeat === 'one' ? 'player.repeatOne' : s.repeat === 'all' ? 'player.repeatAll' : 'player.repeat')}>
                {#if s.repeat === 'one'}<Repeat1 size={24} />{:else}<Repeat size={24} />{/if}
              </button>
            </div>

            <div class="extras">
              <button class="icon-btn lyrics-btn" class:on={lyricsShown} on:click={toggleLyrics} aria-pressed={lyricsShown} aria-label={$t(lyricsShown ? 'lyrics.hide' : 'lyrics.show')} title={$t(lyricsShown ? 'lyrics.hide' : 'lyrics.show')}><svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
                  <mask id="np-lyrics-quotes"><rect width="24" height="24" fill="#fff" /><g fill="#000" stroke="#000" stroke-width="1.3" stroke-linecap="round"><circle cx="9" cy="9.6" r="1.6" stroke="none" /><circle cx="15" cy="9.6" r="1.6" stroke="none" /><path d="M10.5 9.8c0 1.9-1 3.1-2.6 3.7M16.5 9.8c0 1.9-1 3.1-2.6 3.7" fill="none" /></g></mask>
                  <path d="M6 3h12a3.5 3.5 0 0 1 3.5 3.5v8A3.5 3.5 0 0 1 18 18h-5.6l-4.6 3.5a.7.7 0 0 1-1.1-.56V18H6a3.5 3.5 0 0 1-3.5-3.5v-8A3.5 3.5 0 0 1 6 3z" fill="currentColor" mask="url(#np-lyrics-quotes)" />
                </svg></button>
              <button class="icon-btn queue-btn" class:on={showQueue} on:click={() => (showQueue = !showQueue)} aria-pressed={showQueue} aria-label={$t('player.queue')} title={$t('player.queue')}><ListMusic size={22} /></button>
            </div>
          </div>
        </div>

        {#if lyricsShown}
          <div class="side-col lyrics-col" bind:this={lyricsEl} on:animationend={settleMorph} style="--idle-x: {lyricsBox.x}px; --idle-y: {lyricsBox.y}px; --idle-w: {lyricsBox.w}px; --idle-h: {lyricsBox.h}px; --grow-x: {lyricsMorph.grow.x}px; --grow-y: {lyricsMorph.grow.y}px; --grow-s: {lyricsMorph.grow.s}; --shrink-x: {lyricsMorph.shrink.x}px; --shrink-y: {lyricsMorph.shrink.y}px; --shrink-s: {lyricsMorph.shrink.s}">
            {#key track.deezerId}<LyricsView deezerId={track.deezerId} bind:state={lyricsState} />{/key}
          </div>
        {:else if showQueue}
          <div class="side-col queue-col"><QueueView /></div>
        {/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .np-shell {
    position: fixed;
    inset: 0 0 calc(-1 * var(--bottom-overhang));
    z-index: 50;
    --tint-bg: var(--player-dark);
    background: var(--tint-bg);
    transition: --tint-bg 1.2s;
    isolation: isolate;
    will-change: transform;
  }
  :global(:root:has(.np-shell)) {
    background: var(--player-dark);
  }
  .now-playing {
    position: absolute;
    inset: 0 0 var(--bottom-overhang);
    display: flex;
    flex-direction: column;
    padding: 16px 24px max(24px, env(safe-area-inset-bottom));
    overflow-x: hidden;
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  .top {
    display: flex;
    align-items: center;
  }
  .top .icon-btn {
    color: var(--text);
    width: 44px;
    height: 44px;
  }
  .grabber {
    display: none;
  }
  .body {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 64px;
    padding: 24px 0;
  }
  .art {
    width: min(56vh, 42vw);
    aspect-ratio: 1;
    flex-shrink: 0;
    border-radius: 8px;
    --art-shadow: 0 44px 52px -18px rgba(0, 0, 0, 0.36);
  }
  .art-slide {
    position: relative;
    height: 100%;
    border-radius: inherit;
    box-shadow: var(--art-shadow);
  }
  .peek {
    position: absolute;
    top: 0;
    width: 100%;
    height: 100%;
    border-radius: inherit;
    box-shadow: inherit;
    opacity: 0;
    pointer-events: none;
  }
  .peek.next {
    left: calc(100% + 24px);
  }
  .peek.prev {
    right: calc(100% + 24px);
  }
  .art-slide:global(.swiping) .peek {
    opacity: 1;
  }
  .art-back {
    display: none;
    position: absolute;
    inset: 0;
    border-radius: inherit;
    background: none;
    border: 0;
    padding: 0;
    cursor: pointer;
  }
  .art img,
  .placeholder {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border-radius: inherit;
    display: block;
  }
  .placeholder {
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-press);
    color: var(--text-faint);
  }
  .panel,
  .dock {
    display: flex;
    flex-direction: column;
    gap: 28px;
  }
  .panel {
    width: min(480px, 40vw);
  }
  .title-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .title-row :global(.like) {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
  }
  .more {
    position: relative;
    isolation: isolate;
    flex-shrink: 0;
    width: 40px;
    height: 40px;
    color: var(--text);
  }
  .more::before {
    content: '';
    position: absolute;
    inset: 6px;
    z-index: -1;
    border-radius: 50%;
    background: rgba(255, 255, 255, 0.16);
  }
  @media (hover: hover) {
    .more:hover::before {
      background: rgba(255, 255, 255, 0.24);
    }
  }
  .more.sleeping::after {
    content: '';
    position: absolute;
    top: 4px;
    right: 4px;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--accent);
  }
  .meta {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .title {
    display: block;
    overflow: hidden;
    white-space: nowrap;
    padding-bottom: 0.08em;
    padding-top: 0.08em;
    margin-top: -0.08em;
    font-size: clamp(24px, 3vw, 40px);
    font-weight: 800;
    letter-spacing: -0.03em;
    line-height: 1.1;
  }
  .title > span {
    display: inline-block;
  }
  .title:global(.marquee-on) {
    -webkit-mask-image: linear-gradient(90deg, transparent 0, #000 var(--marquee-fade), #000 calc(100% - 16px), transparent);
    mask-image: linear-gradient(90deg, transparent 0, #000 var(--marquee-fade), #000 calc(100% - 16px), transparent);
  }
  .artist {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    font-size: clamp(18px, 1.9vw, 28px);
    line-height: 1.2;
    color: rgba(255, 255, 255, 0.62);
  }
  @media (hover: hover) {
    a.title:hover > span {
      text-decoration: underline;
    }
  }
  .times {
    display: flex;
    justify-content: space-between;
    font-size: 12px;
    margin-top: 4px;
  }
  .controls,
  .extras {
    display: grid;
    grid-template-columns: 48px 1fr 48px 1fr 72px 1fr 48px 1fr 48px;
    align-items: center;
    justify-items: center;
  }
  .controls > :global(:nth-child(1)) {
    grid-column: 1;
  }
  .controls > :global(:nth-child(2)) {
    grid-column: 3;
  }
  .controls > :global(:nth-child(3)) {
    grid-column: 5;
  }
  .controls > :global(:nth-child(4)) {
    grid-column: 7;
  }
  .controls > :global(:nth-child(5)) {
    grid-column: 9;
  }
  .controls .icon-btn {
    color: rgba(255, 255, 255, 0.85);
    width: 48px;
    height: 48px;
  }
  .controls .icon-btn.on {
    color: var(--player-accent);
  }
  .icon-btn.big {
    color: var(--text);
  }
  .extras .icon-btn {
    width: 44px;
    height: 44px;
    border-radius: 10px;
    color: rgba(255, 255, 255, 0.6);
  }
  @media (hover: hover) {
    .extras .icon-btn:hover {
      color: var(--text);
    }
  }
  .lyrics-btn {
    grid-column: 3;
  }
  .queue-btn {
    grid-column: 7;
  }
  .extras .icon-btn.on {
    background: rgba(255, 255, 255, 0.82);
    color: var(--player-dark);
  }

  .body.with-side {
    display: grid;
    grid-template-columns: auto minmax(0, 680px);
    grid-template-rows: auto auto;
    align-content: center;
    justify-content: center;
    column-gap: clamp(32px, 6vw, 96px);
    row-gap: 24px;
    min-height: 0;
  }
  .with-side .art {
    --art-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
    width: min(42vh, 30vw);
    grid-column: 1;
    grid-row: 1;
    align-self: end;
  }
  .with-side .panel {
    width: min(42vh, 30vw);
    min-width: 300px;
    grid-column: 1;
    grid-row: 2;
    align-self: start;
  }
  .with-side .title {
    font-size: clamp(22px, 2.2vw, 30px);
  }
  .with-side .artist {
    font-size: clamp(17px, 1.5vw, 22px);
  }
  .queue-mode .controls .dup {
    visibility: hidden;
  }
  .side-col {
    grid-column: 2;
    grid-row: 1 / 3;
    height: min(80vh, 820px);
    min-width: 0;
  }

  @media (min-width: 901px) {
    .np-shell {
      --idle-ease: cubic-bezier(0.22, 1, 0.36, 1);
    }
    .art,
    .meta {
      transition: transform 0.9s var(--idle-ease);
    }
    .art {
      transform-origin: 0 0;
      transition:
        transform 0.9s var(--idle-ease),
        border-radius 0.9s var(--idle-ease);
    }
    .top,
    .dock,
    .title-row :global(.like),
    .title-row .more {
      transition:
        opacity 0.5s ease,
        visibility 0s;
    }
    .idle .art,
    .idle .meta {
      transition-duration: 1.4s;
    }
    .meta {
      transform-origin: 0 100%;
    }
    .idle .meta {
      transform: translate(var(--idle-x), var(--idle-y)) scale(var(--idle-s));
    }
    .idle .art {
      transform: translate(var(--idle-x), var(--idle-y)) scale(var(--idle-s));
      border-radius: calc(8px / var(--idle-s));
    }
    .lyrics-col {
      position: relative;
      transition: opacity 0.4s ease;
    }
    .idle-cover .lyrics-col {
      opacity: 0;
    }
    .lyrics-col :global(.lyrics) {
      transform-origin: 0 0;
      animation: np-lyrics-shrink 0.9s var(--idle-ease);
    }
    .idle-lyrics .lyrics-col :global(.lyrics) {
      position: absolute;
      left: var(--idle-x);
      top: var(--idle-y);
      width: var(--idle-w);
      height: var(--idle-h);
      animation: np-lyrics-grow 1.4s var(--idle-ease);
    }
    .idle-lyrics .lyrics-col :global(.line) {
      font-size: clamp(32px, 3.4vw, 64px);
      text-wrap: balance;
    }
    .idle-lyrics .lyrics-col :global(.static .line) {
      font-size: clamp(26px, 2.6vw, 44px);
    }
    .idle .lyrics-col :global(.line:hover) {
      background: none;
    }
    .idle .lyrics-col :global(.lyrics:not(.static) .line:hover) {
      filter: blur(calc(var(--d) * 0.5px));
    }
    @keyframes -global-np-lyrics-grow {
      from {
        opacity: 0.3;
        transform: translate(var(--grow-x), var(--grow-y)) scale(var(--grow-s));
      }
    }
    @keyframes -global-np-lyrics-shrink {
      from {
        opacity: 0.3;
        transform: translate(var(--shrink-x), var(--shrink-y)) scale(var(--shrink-s));
      }
    }
    .meta-wide .meta {
      flex: none;
      width: var(--idle-w);
    }
    .meta > * {
      transition: opacity 0.22s ease;
    }
    .title-hidden .meta > * {
      opacity: 0;
    }
    .idle .top,
    .idle .dock,
    .idle .title-row :global(.like),
    .idle .title-row .more,
    .meta-wide .title-row :global(.like),
    .meta-wide .title-row .more {
      opacity: 0;
      visibility: hidden;
      transition:
        opacity 0.6s ease,
        visibility 0s 0.6s;
    }
    .np-shell.idle,
    .np-shell.idle :global(*) {
      cursor: none;
    }
  }
  @media (min-width: 901px) and (prefers-reduced-motion: reduce) {
    .art,
    .meta,
    .idle .art,
    .idle .meta {
      transition-duration: 0s;
    }
    .lyrics-col :global(.lyrics),
    .idle-lyrics .lyrics-col :global(.lyrics) {
      animation: none;
    }
  }

  @media (max-width: 900px) {
    .now-playing {
      padding: max(4px, env(safe-area-inset-top)) 24px calc(12px + env(safe-area-inset-bottom));
      scrollbar-width: none;
    }
    .now-playing::-webkit-scrollbar {
      display: none;
    }
    .top {
      justify-content: center;
    }
    .top .close {
      width: 72px;
      height: 28px;
    }
    .chev {
      display: none;
    }
    .grabber {
      display: block;
      width: 40px;
      height: 5px;
      border-radius: 3px;
      background: rgba(255, 255, 255, 0.4);
    }
    .body {
      flex-direction: column;
      align-items: center;
      justify-content: flex-start;
      gap: 0;
      padding: 0;
      min-height: 0;
    }
    .body {
      --art-top: clamp(8px, 4svh, 40px);
      --title-top: clamp(16px, 5svh, 52px);
      --title-h: 58px;
      --art-w: min(100vw - 48px, 520px, calc(100svh - 430px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));
    }
    @supports not (height: 1svh) {
      .body {
        --art-top: clamp(8px, 4vh, 40px);
        --title-top: clamp(16px, 5vh, 52px);
        --art-w: min(100vw - 48px, 520px, calc(100vh - 430px));
      }
    }
    .art {
      width: var(--art-w);
      margin-top: var(--art-top);
      --art-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
    }
    .panel {
      flex: 1;
      width: min(100%, 520px);
      gap: 0;
    }
    .title-row {
      height: var(--title-h);
      margin-top: var(--title-top);
      margin-right: -8px;
    }
    .title {
      font-size: 24px;
    }
    .artist {
      font-size: 21px;
    }
    .dock {
      flex: 1;
      gap: 0;
    }
    .progress {
      margin-top: clamp(12px, 2.5svh, 26px);
    }
    .controls {
      margin: auto 0;
      padding: 16px 0;
    }
    .extras {
      margin-bottom: clamp(0px, 2vh, 20px);
    }

    .body.with-side {
      position: relative;
      display: flex;
      justify-content: flex-start;
      gap: 0;
      overflow-x: visible;
      overflow-y: clip;
      width: min(100%, 520px);
      margin: 0 auto;
    }
    .body.with-side::before {
      content: '';
      flex: none;
      height: calc(var(--art-top) + var(--art-w) + var(--title-top) + var(--title-h));
    }
    .with-side .art {
      position: absolute;
      top: 12px;
      left: 0;
      width: 60px;
      margin: 0;
      border-radius: 6px;
      box-shadow: 0 4px 16px rgba(0, 0, 0, 0.45);
    }
    .with-side .art {
      overflow: hidden;
    }
    .with-side .art-slide {
      box-shadow: none;
    }
    .with-side .peek.next {
      left: 100%;
    }
    .with-side .peek.prev {
      right: 100%;
    }
    .with-side .art-back {
      display: block;
    }
    .with-side .panel {
      display: contents;
    }
    .with-side .title-row {
      position: absolute;
      top: 12px;
      left: 74px;
      right: 0;
      height: 60px;
      margin-top: 0;
    }
    .with-side .title {
      font-size: 18px;
      font-weight: 700;
      letter-spacing: -0.02em;
    }
    .with-side .artist {
      font-size: 16px;
    }
    .with-side .meta {
      gap: 2px;
    }
    .with-side .side-col {
      position: absolute;
      top: 84px;
      left: 0;
      right: 0;
      height: auto;
    }
    .with-side .lyrics-col {
      bottom: 0;
      left: -8px;
      right: -8px;
      --lyrics-cut: var(--dock-h);
      transition: --lyrics-cut 0.45s ease;
    }
    .with-side .queue-col {
      bottom: var(--dock-h);
      padding-top: 6px;
    }
    .with-side .dock {
      align-self: stretch;
      z-index: 1;
      transition:
        opacity 0.45s ease,
        transform 0.45s ease;
    }
    .dock-hidden .with-side .lyrics-col {
      --lyrics-cut: 0px;
    }
    .dock-hidden .with-side .dock {
      opacity: 0;
      transform: translateY(24px);
      visibility: hidden;
      transition:
        opacity 0.45s ease,
        transform 0.45s ease,
        visibility 0s 0.45s;
    }
  }
</style>
