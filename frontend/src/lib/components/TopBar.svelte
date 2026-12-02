<script>
  import { onMount } from 'svelte';
  import { navStore, paths, link } from '../stores/nav.js';
  import House from '@lucide/svelte/icons/house';
  import Library from '@lucide/svelte/icons/library';
  import SearchField from './SearchField.svelte';
  import AccountMenu from './AccountMenu.svelte';
  import Logo from './Logo.svelte';
  import { t } from '../i18n.js';

  let searchField;

  onMount(() => {
    const onGlobalKey = (e) => {
      const typing = /^(INPUT|TEXTAREA)$/.test(document.activeElement?.tagName);
      if ((e.key === '/' && !typing) || (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey))) {
        e.preventDefault();
        searchField.focus();
      }
    };
    window.addEventListener('keydown', onGlobalKey);
    return () => window.removeEventListener('keydown', onGlobalKey);
  });

  $: libraryActive = ['library', 'liked', 'uploads'].includes($navStore.view);
</script>

<header class="topbar">
  <a class="brand" href={paths.home()} use:link aria-label="kaikku">
    <Logo />
    <span class="brand-name">kaikku</span>
  </a>

  <a class="round-btn" class:active={$navStore.view === 'home'} href={paths.home()} use:link aria-label={$t('nav.home')} title={$t('nav.home')}>
    <House size={24} />
  </a>
  <SearchField bind:this={searchField} />
  <a class="round-btn" class:active={libraryActive} href={paths.library()} use:link aria-label={$t('nav.library')} title={$t('nav.library')}>
    <Library size={24} />
  </a>

  <div class="right">
    <AccountMenu />
  </div>
</header>

<style>
  .topbar {
    height: var(--topbar-h);
    display: grid;
    grid-template-columns: 1fr auto minmax(0, 480px) auto 1fr;
    align-items: center;
    gap: 8px;
    padding: 0 16px 0 20px;
    background: #000;
    position: relative;
    z-index: 20;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 10px;
    justify-self: start;
    margin-right: 8px;
  }
  .brand-name {
    font-family: var(--font-display);
    font-weight: 800;
    font-size: 19px;
    letter-spacing: -0.03em;
  }
  .round-btn {
    width: 48px;
    height: 48px;
    flex-shrink: 0;
    border-radius: 50%;
    background: var(--bg-card);
    color: var(--text-dim);
    display: flex;
    align-items: center;
    justify-content: center;
    transition:
      color 0.15s,
      transform 0.1s,
      background-color 0.15s;
  }
  @media (hover: hover) {
    .round-btn:hover {
      color: var(--text);
      background: var(--bg-hover);
      transform: scale(1.04);
    }
  }
  .round-btn.active {
    color: var(--text);
  }
  .right {
    justify-self: end;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  @media (max-width: 768px) {
    .topbar {
      display: none;
    }
  }
</style>
