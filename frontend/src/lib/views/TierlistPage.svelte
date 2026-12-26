<script>
  import { t } from '../i18n.js';
  import { pageTint } from '../stores/theme.js';
  import { navStore, navigate, paths } from '../stores/nav.js';
  import { toast } from '../stores/toast.js';
  import { newDraft, loadDraft, saveDraft, clearDraft } from '../tierlist/model.js';
  import TierlistSource from '../components/tierlist/TierlistSource.svelte';
  import TierlistSetup from '../components/tierlist/TierlistSetup.svelte';
  import TierlistBoard from '../components/tierlist/TierlistBoard.svelte';

  pageTint().none();

  let draft = loadDraft();
  let picked = null;
  let pickedAt = '';
  let warned = false;

  $: address = $navStore.source ? `${$navStore.source.kind}:${$navStore.source.id}` : '';
  $: if (picked && pickedAt !== address) picked = null;
  function pick(e) {
    picked = e.detail;
    pickedAt = address;
  }

  $: if (draft) persist(draft);
  function persist(d) {
    if (saveDraft(d) || warned) return;
    warned = true;
    toast($t('tier.draftFull'), 'error');
  }

  function start(e) {
    const { title, system, items } = e.detail;
    draft = newDraft({ source: picked.source, title, system, items });
    picked = null;
    document.querySelector('main')?.scrollTo({ top: 0 });
  }

  function back() {
    if (picked.source.kind !== 'artist') navigate(paths.tierlist(), { replace: true });
    picked = null;
  }

  function restart() {
    if (!confirm($t('tier.restartConfirm'))) return;
    clearDraft();
    draft = null;
    picked = null;
    warned = false;
    navigate(paths.tierlist());
  }
</script>

<div class="page-pad">
  {#if draft}
    <TierlistBoard bind:draft on:restart={restart} />
  {:else if picked}
    <TierlistSetup {picked} on:back={back} on:start={start} />
  {:else}
    <TierlistSource on:pick={pick} />
  {/if}
</div>
