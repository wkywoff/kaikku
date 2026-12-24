<script>
  import { lang } from '../stores/settings.js';
  import { t } from '../i18n.js';
  import { longDate } from '../format.js';

  export let date = '';
  export let label = '';
  export let copyright = [];

  $: day = longDate(date, $lang);
</script>

{#if day || label || copyright.length}
  <footer class="release muted">
    {#if day}<div>{day}</div>{/if}
    {#if label}<div class="small">{$t('album.label', { label })}</div>{/if}
    {#each copyright as line}<div class="small">{line}</div>{/each}
  </footer>
{/if}

<style>
  .release {
    padding: 32px 12px 0;
    font-size: 14px;
  }
  .small {
    font-size: 13px;
  }
</style>
