<script>
  import { onMount } from 'svelte';
  import UserRound from '@lucide/svelte/icons/user-round';
  import { sized, srcsetOf } from '../imageproxy.js';
  import { fitFontSize } from '../fitTitle.js';

  export let header = '';
  export let avatar = '';
  export let kind = '';
  export let title = '';

  const HEADER_WIDTHS = [1494, 2660];
  const HEADER_SIZES = '(max-width: 768px) 100vw, calc(100vw - 360px)';
  const MAX_SCROLL = 900;

  let banner;
  let info;
  let probe;
  let fontSize = 0;
  let y = 0;

  function fit() {
    if (!info || !probe) return;
    const cs = getComputedStyle(info);
    fontSize = fitFontSize(
      info.clientWidth,
      probe.getBoundingClientRect().width / 100,
      parseFloat(cs.getPropertyValue('--fit-min')),
      parseFloat(cs.getPropertyValue('--fit-max')),
    );
  }

  $: title, queueMicrotask(fit);

  onMount(() => {
    const ro = new ResizeObserver(fit);
    ro.observe(info);
    document.fonts?.ready.then(fit);
    const main = banner.closest('main');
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

<header class="artist-header" style:--y="{y}px">
  <div class="banner" bind:this={banner}>
    <img src={sized(header, 1494)} srcset={srcsetOf(header, HEADER_WIDTHS)} sizes={HEADER_SIZES} alt="" />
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
      <div class="ruler" aria-hidden="true"><span class="probe" bind:this={probe}>{title}</span></div>
      <h1 style:font-size={fontSize ? `${fontSize}px` : null}>{title}</h1>
      <div class="meta"><slot name="meta" /></div>
    </div>
  </div>
</header>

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
    right: 0;
    top: 0;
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
  }
</style>
