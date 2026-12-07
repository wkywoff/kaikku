<script>
  import { t } from '../i18n.js';
  import { lang } from '../stores/settings.js';
  import { me } from '../stores/me.js';
  import { shareCardModel, shareCardBlob } from '../shareCard.js';
  import ImageDialog from './ImageDialog.svelte';

  export let data;

  $: image = shareCardBlob(shareCardModel(data, { lang: $lang, username: $me?.username }));
</script>

<ImageDialog title={$t('wrapped.shareTitle')} {image} fileName="kaikku-{data.year}.png" ratio="9 / 16" on:close />
