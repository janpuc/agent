<script lang="ts">
  import type { Snippet } from 'svelte';
  import { closeDialog, dismiss } from './state';
  let { id, title, phone = false, children }: { id: string; title: string; phone?: boolean; children: Snippet } = $props();
</script>

<dialog {id} aria-labelledby={id + '-dialog-title'} class:phone-dialog={phone} onclose={closeDialog} tabindex="-1">
  <header class="spread">
    <h2 id={id + '-dialog-title'}>{title}</h2>
    <button type="button" class="btn close" aria-label={'Close ' + title} title="Close" aria-keyshortcuts="Escape" onclick={dismiss}><span aria-hidden="true">×</span></button>
  </header>
  {@render children()}
</dialog>
