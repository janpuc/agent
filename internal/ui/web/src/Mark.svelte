<script lang="ts">
  // The Panes mark from public/icon.svg and public/favicon.svg, inline so it needs no request.
  // Under 32 px it uses the favicon geometry, whose gaps land on whole pixels.
  let { size = 22 }: { size?: number } = $props();
  const small = $derived(size < 32);
</script>

<svg class="mark" width={size} height={size} viewBox="0 0 64 64" aria-hidden="true" focusable="false">
  <rect width="64" height="64" rx="14" fill="#111318"/>
  {#if small}
    <rect x="12" y="12" width="16" height="40" rx="2" fill="#A7ADBA"/>
    <rect x="36" y="12" width="16" height="16" rx="2" fill="#2563EB"/>
    <rect x="36" y="36" width="16" height="16" rx="2" fill="#A7ADBA"/>
  {:else}
    <rect x="14" y="14" width="16" height="36" rx="3" fill="#A7ADBA"/>
    <rect x="34" y="14" width="16" height="16" rx="3" fill="#2563EB"/>
    <rect x="34" y="34" width="16" height="16" rx="3" fill="#A7ADBA"/>
  {/if}
</svg>
