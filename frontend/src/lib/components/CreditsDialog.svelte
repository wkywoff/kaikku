<script>
  import { createEventDispatcher, onMount } from 'svelte';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { api } from '../api.js';
  import { t } from '../i18n.js';
  import { paths, link } from '../stores/nav.js';
  import { groupCredits, roleKey, groupKey } from '../credits.js';
  import { followedIds, toggleFollow } from '../stores/collection.js';
  import Dialog from './Dialog.svelte';
  import FollowButton from './FollowButton.svelte';

  export let track;

  const dispatch = createEventDispatcher();
  let credits = null;
  let error = '';

  onMount(async () => {
    try {
      credits = await api.trackCredits(track.deezerId);
    } catch (e) {
      error = e.message;
    }
  });

  const named = (key, raw) => (key ? $t(key) : raw);
  $: groups = groupCredits(credits?.people);
</script>

<Dialog title={$t('credits.title')} width={460} lift={false} on:close={() => dispatch('close')}>
  <p class="track">{track.title}</p>
  <div class="scroll">
    {#if error}
      <p class="error-text">{error}</p>
    {:else if !credits}
      <div class="loading"><LoaderCircle class="spin" size={24} /></div>
    {:else if !groups.length && !credits.sources.length}
      <p class="empty">{$t('credits.none')}</p>
    {:else}
      {#each groups as group}
        <section>
          <h3>{named(groupKey(group.name), group.name)}</h3>
          <ul>
            {#each group.people as person}
              {@const following = !!person.artistId && $followedIds.has(person.artistId)}
              <li>
                <div class="who">
                  {#if person.artistId}
                    <a class="name" href={paths.artist(person.artistId)} use:link on:click={() => dispatch('close')}>{person.name}</a>
                  {:else}
                    <span class="name">{person.name}</span>
                  {/if}
                  <span class="roles">{person.roles.map((r) => named(roleKey(r), r)).join(' • ')}</span>
                </div>
                {#if person.artistId}
                  <FollowButton {following} label={$t(following ? 'artist.following' : 'artist.follow')} on:click={() => toggleFollow(person.artistId)} />
                {/if}
              </li>
            {/each}
          </ul>
        </section>
      {/each}
      {#if credits.sources.length}
        <section class="sources">
          <h4>{$t('credits.sources')}</h4>
          {#each credits.sources as source}<span class="roles">{source}</span>{/each}
        </section>
      {/if}
    {/if}
  </div>
</Dialog>

<style>
  .track {
    margin: -12px 0 0;
    padding: 0 0 16px;
    margin-left: -24px;
    margin-right: -24px;
    padding-left: 24px;
    padding-right: 24px;
    border-bottom: 1px solid var(--border);
    font-size: 16px;
    font-weight: 700;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .scroll {
    height: min(440px, 60vh);
    overflow-y: auto;
    margin: -16px -24px -24px 0;
    padding: 24px 24px 24px 0;
    display: flex;
    flex-direction: column;
    gap: 28px;
  }
  .loading {
    display: flex;
    justify-content: center;
    padding: 48px 0;
  }
  .empty {
    margin: 0;
    color: var(--text-dim);
    font-size: 15px;
  }
  h3 {
    margin: 0 0 14px;
    font-size: 20px;
    font-weight: 700;
  }
  h4 {
    margin: 0 0 4px;
    font-size: 15px;
    font-weight: 700;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .who {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .name {
    font-size: 16px;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  @media (hover: hover) {
    a.name:hover {
      text-decoration: underline;
    }
  }
  .roles {
    font-size: 14px;
    color: var(--text-dim);
  }
  .sources {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  li :global(.follow) {
    flex-shrink: 0;
    height: 32px;
    font-size: 13px;
  }
</style>
