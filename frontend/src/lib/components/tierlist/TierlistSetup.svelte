<script>
  import { createEventDispatcher } from 'svelte';
  import { t } from '../../i18n.js';
  import { lang } from '../../stores/settings.js';
  import { sized } from '../../imageproxy.js';
  import { recordTypeLabel, tracksCount, releasesCount } from '../../format.js';
  import { SYSTEMS } from '../../tierlist/model.js';
  import PageHead from '../PageHead.svelte';
  import Segmented from '../Segmented.svelte';
  import TierlistChosen from './TierlistChosen.svelte';
  import Disc3 from '@lucide/svelte/icons/disc-3';

  export let picked;

  const dispatch = createEventDispatcher();

  let title = picked.title;
  let system = 'letters';
  let selected = new Set(picked.items.map((item) => item.id));

  $: total = picked.items.length;
  $: count = picked.items[0]?.kind === 'release' ? releasesCount : tracksCount;
  $: allOn = selected.size === total;

  function toggle(id) {
    if (selected.has(id)) selected.delete(id);
    else selected.add(id);
    selected = selected;
  }

  function toggleAll() {
    selected = allOn ? new Set() : new Set(picked.items.map((item) => item.id));
  }

  function start() {
    dispatch('start', { title: title.trim() || picked.title, system, items: picked.items.filter((item) => selected.has(item.id)) });
  }

  const subtitle = (item) =>
    [item.kind === 'release' ? recordTypeLabel(item.recordType, $lang) : item.artist, item.year && picked.source.kind !== 'album' ? item.year : ''].filter(Boolean).join(' • ');
</script>

<PageHead title={$t('tier.title')} />

<TierlistChosen name={picked.source.name} image={picked.source.image} round={picked.source.kind === 'artist'}>
  <button class="text-btn" on:click={() => dispatch('back')}>{$t(picked.source.kind === 'artist' ? 'tier.changeFilters' : 'tier.change')}</button>
</TierlistChosen>

<div class="setup">
  <label class="field">
    <span>{$t('tier.name')}</span>
    <input class="input" type="text" bind:value={title} maxlength="120" />
  </label>

  <div class="field">
    <span>{$t('tier.system')}</span>
    <Segmented options={SYSTEMS.map((s) => [s, $t(`tier.system.${s}`)])} value={system} label={$t('tier.system')} on:change={(e) => (system = e.detail)} />
  </div>

  <div class="actions">
    <button class="pill primary lg" disabled={!selected.size} on:click={start}>{$t('tier.rate', { what: count(selected.size, $lang) })}</button>
  </div>

  <div class="list-head">
    <span class="muted">{$t('tier.selected', { n: selected.size, total })}</span>
    <button class="text-btn" on:click={toggleAll}>{$t(allOn ? 'tier.selectNone' : 'tier.selectAll')}</button>
  </div>

  <ul class="items">
    {#each picked.items as item (item.id)}
      <li>
        <label class="item" class:off={!selected.has(item.id)}>
          <input type="checkbox" checked={selected.has(item.id)} on:change={() => toggle(item.id)} />
          <span class="cover">
            {#if item.coverUrl}<img src={sized(item.coverUrl, 120)} alt="" loading="lazy" />{:else}<Disc3 size={20} />{/if}
          </span>
          <span class="text">
            <span class="title">{item.title}</span>
            {#if subtitle(item)}<span class="sub">{subtitle(item)}</span>{/if}
          </span>
        </label>
      </li>
    {/each}
  </ul>
</div>

<style>
  .setup {
    max-width: 720px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .field > span {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-dim);
  }
  .field .input {
    max-width: 480px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .list-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-top: 8px;
    font-size: 14px;
  }
  .items {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    cursor: pointer;
  }
  @media (hover: hover) {
    .item:hover {
      background: var(--bg-hover);
    }
  }
  .item input {
    width: 18px;
    height: 18px;
    margin: 0;
    flex-shrink: 0;
    accent-color: var(--accent);
  }
  .cover {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 4px;
    overflow: hidden;
    background: var(--bg-card);
    color: var(--text-dim);
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .text {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title,
  .sub {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    font-size: 15px;
  }
  .sub {
    font-size: 13px;
    color: var(--text-dim);
  }
  .item.off .cover,
  .item.off .text {
    opacity: 0.45;
  }
</style>
