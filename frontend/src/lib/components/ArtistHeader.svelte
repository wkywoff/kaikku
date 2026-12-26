<script>
  import { onMount, tick } from 'svelte';
  import UserRound from '@lucide/svelte/icons/user-round';
  import { sized, srcsetOf } from '../imageproxy.js';
  import { fitFontSize } from '../fitTitle.js';

  export let header = '';
  export let avatar = '';
  export let kind = '';
  export let title = '';
  export let poster = false;

  const HEADER_WIDTHS = [1494, 2660];
  const HEADER_SIZES = '(max-width: 768px) 100vw, calc(100vw - 360px)';
  const POSTER_SIZES = '(max-width: 768px) 100vw, calc(100vw - 296px)';
  const MAX_SCROLL = 900;
  const POSTER_WIDTH = 0.98;
  const POSTER_TWO_LINES_BELOW = 64;
  const POSTER_GAP = 20;

  let root;
  let info;
  let probe;
  let halfProbes = [];
  let fontSize = 0;
  let lines = [];
  let nameEl;
  let overhang = 0;

  async function measureOverhang() {
    await tick();
    if (!poster || !nameEl || !root) return;
    const below = nameEl.getBoundingClientRect().bottom - root.getBoundingClientRect().bottom;
    overhang = Math.max(0, Math.ceil(below)) + POSTER_GAP;
  }
  let y = 0;

  function halves(text) {
    const words = text.split(' ');
    let best = [text];
    let longest = Infinity;
    for (let i = 1; i < words.length; i++) {
      const pair = [words.slice(0, i).join(' '), words.slice(i).join(' ')];
      const n = Math.max(pair[0].length, pair[1].length);
      if (n < longest) [best, longest] = [pair, n];
    }
    return best;
  }

  const unitOf = (el) => (el ? el.getBoundingClientRect().width / 100 : 0);

  function fit() {
    const box = poster ? root : info;
    if (!box || !probe) return;
    const cs = getComputedStyle(box);
    const min = parseFloat(cs.getPropertyValue('--fit-min'));
    const max = parseFloat(cs.getPropertyValue('--fit-max'));
    const width = box.clientWidth * (poster ? POSTER_WIDTH : 1);
    fontSize = fitFontSize(width, unitOf(probe), min, max);
    lines = [title];
    if (poster && split.length === 2 && fontSize < POSTER_TWO_LINES_BELOW) {
      fontSize = fitFontSize(width, Math.max(...halfProbes.map(unitOf)), min, max);
      lines = split;
    }
    measureOverhang();
  }

  $: stored = header.startsWith('/media/');
  $: headerSrc = stored ? header : sized(header, 1494);
  $: headerSrcset = stored ? undefined : srcsetOf(header, HEADER_WIDTHS);
  $: split = halves(title);
  $: poster, split, queueMicrotask(fit);

  let ro;
  $: if (ro && root) {
    ro.disconnect();
    ro.observe(root);
  }

  onMount(() => {
    ro = new ResizeObserver(fit);
    document.fonts?.ready.then(fit);
    const main = root.closest('main');
    const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
    let frame = 0;
    const onScroll = () => {
      if (frame) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        y = Math.min(main.scrollTop, MAX_SCROLL);
      });
    };
    if (main && !still) main.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      ro.disconnect();
      main?.removeEventListener('scroll', onScroll);
      cancelAnimationFrame(frame);
    };
  });
</script>

<div class="ruler" aria-hidden="true">
  <span class="probe" class:caps={poster} bind:this={probe}>{title}</span>
  {#each split as half, i}<span class="probe" class:caps={poster} bind:this={halfProbes[i]}>{half}</span>{/each}
</div>

{#if poster}
  <header class="poster" bind:this={root} style:--y="{y}px" style:margin-bottom="{overhang}px">
    <div class="photo">
      <img src={headerSrc} srcset={headerSrcset} sizes={POSTER_SIZES} alt="" />
    </div>
    <div class="top page-pad">
      {#if kind}<span class="kind">{kind}</span>{/if}
      <span class="meta"><slot name="meta" /></span>
    </div>
    <h1 bind:this={nameEl} aria-label={title} style:font-size={fontSize ? `${fontSize}px` : null}>
      {#each lines as line}<span class="line">{line}</span>{/each}
    </h1>
  </header>
{:else}
  <header class="artist-header" bind:this={root} style:--y="{y}px">
    <div class="banner">
      <img src={headerSrc} srcset={headerSrcset} sizes={HEADER_SIZES} alt="" />
    </div>
    <div class="row">
      <div class="avatar">
        {#if avatar}
          <img src={sized(avatar, 320)} srcset={srcsetOf(avatar, [160, 320, 640])} sizes="168px" alt="" />
        {:else}
          <UserRound size={64} />
        {/if}
      </div>
      <div class="info" bind:this={info}>
        {#if kind}<span class="kind">{kind}</span>{/if}
        <h1 style:font-size={fontSize ? `${fontSize}px` : null}>{title}</h1>
        <div class="meta"><slot name="meta" /></div>
      </div>
    </div>
  </header>
{/if}

<style>
  .artist-header {
    padding-top: 16px;
  }
  .banner {
    height: clamp(220px, 28vw, 420px);
    border-radius: 12px;
    overflow: hidden;
    background: var(--bg-press);
    box-shadow: 0 8px 28px rgba(0, 0, 0, 0.35);
  }
  .banner img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: 50% 30%;
    display: block;
    transform: translateY(calc(var(--y) * 0.12)) scale(1.03);
  }
  .row {
    position: relative;
    display: flex;
    align-items: flex-start;
    gap: 24px;
    margin-top: -84px;
    padding: 0 28px 8px;
  }
  .avatar {
    width: 168px;
    height: 168px;
    flex-shrink: 0;
    border-radius: 50%;
    overflow: hidden;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-press);
    color: var(--text-faint);
    box-shadow:
      0 0 0 6px var(--bg),
      0 10px 30px rgba(0, 0, 0, 0.5);
  }
  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .info {
    --fit-min: 28px;
    --fit-max: 64px;
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: 1;
    min-width: 0;
    padding-top: 100px;
  }
  .kind {
    font-size: 14px;
    font-weight: 500;
  }
  h1,
  .probe {
    font-family: var(--font-display);
    font-weight: 800;
    letter-spacing: -0.03em;
  }
  h1 {
    font-size: var(--fit-min);
    line-height: 1.05;
    margin: 0;
    overflow-wrap: anywhere;
  }
  .ruler {
    position: absolute;
    left: 0;
    width: 0;
    height: 0;
    overflow: hidden;
    visibility: hidden;
    pointer-events: none;
  }
  .probe {
    position: absolute;
    left: 0;
    top: 0;
    font-size: 100px;
    white-space: nowrap;
  }
  .probe.caps,
  .poster h1 {
    text-transform: uppercase;
    letter-spacing: -0.06em;
    font-weight: 900;
  }

  .poster {
    --fit-min: 32px;
    --fit-max: 340px;
    position: relative;
    overflow-x: clip;
    height: clamp(380px, 38vw, 560px);
    isolation: isolate;
  }
  .photo {
    position: absolute;
    inset: 0;
    overflow: hidden;
    background: var(--bg-press);
  }
  .photo img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: 50% 30%;
    display: block;
    transform: scale(calc(1.04 + var(--y) / 4000));
    transform-origin: 50% 40%;
  }
  .photo::after {
    content: '';
    position: absolute;
    inset: 0;
    background: linear-gradient(to top, rgba(0, 0, 0, 0.55), transparent 45%);
  }
  .top {
    position: relative;
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 16px;
    padding-top: 24px;
    text-transform: uppercase;
    letter-spacing: 0.14em;
    text-shadow: 0 2px 20px rgba(0, 0, 0, 0.35);
  }
  .top .kind,
  .top .meta {
    font-size: 12px;
    font-weight: 700;
    color: #fff;
  }
  .poster h1 {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    transform: translateY(0.36em);
    text-align: center;
    pointer-events: none;
    line-height: 0.8;
    color: #fff;
    white-space: nowrap;
    overflow-wrap: normal;
    text-shadow: 0 2px 20px rgba(0, 0, 0, 0.35);
  }
  .line {
    display: block;
  }
  .meta {
    font-size: 14px;
    color: rgba(255, 255, 255, 0.85);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
  }

  @media (max-width: 768px) {
    .artist-header {
      padding-top: 12px;
    }
    .row {
      flex-direction: column;
      align-items: center;
      text-align: center;
      margin-top: -70px;
      gap: 12px;
      padding: 0 0 8px;
    }
    .avatar {
      width: 140px;
      height: 140px;
    }
    .info {
      --fit-min: 24px;
      --fit-max: 34px;
      align-items: center;
      width: 100%;
      padding-top: 0;
    }
    .meta {
      justify-content: center;
    }
    .poster {
      --fit-min: 14px;
      height: clamp(340px, 110vw, 460px);
    }
    .top {
      flex-direction: column;
      gap: 4px;
      padding-top: 16px;
    }
    .top .meta {
      justify-content: flex-start;
    }
  }
</style>
