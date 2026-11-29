<script lang="ts">
  let { name }: { name: string } = $props();
</script>

<svg class="icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  {#if name === 'chevron'}<path d="m4 6 4 4 4-4"/>
  {:else if name === 'back'}<path d="M13 8H3l4-4M3 8l4 4"/>
  {:else if name === 'arrow'}<path d="M3 8h10L9 4m4 4-4 4"/>
  {:else if name === 'escape'}<path d="M7 2.2a5.9 5.9 0 1 1-4.8 5M3 3l5.4 5.4M3 6.7V3h3.7"/>
  {:else if name === 'needs'}<circle cx="8" cy="8" r="6"/><path d="M8 5.2v3.2m0 2.2h.01"/>
  {:else if name === 'today'}<rect x="2.5" y="3.5" width="11" height="10" rx="2"/><path d="M5 2v3m6-3v3M2.5 7h11"/>
  {:else if name === 'projects'}<rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1"/><rect x="9" y="2.5" width="4.5" height="4.5" rx="1"/><rect x="2.5" y="9" width="4.5" height="4.5" rx="1"/><rect x="9" y="9" width="4.5" height="4.5" rx="1"/>
  {:else if name === 'moon'}<path d="M13.2 10A5.8 5.8 0 0 1 6 2.8 5.7 5.7 0 1 0 13.2 10Z"/>
  {:else if name === 'system'}<circle cx="8" cy="8" r="6"/><path d="M8 2a6 6 0 0 0 0 12Z" fill="currentColor"/>
  {:else if name === 'sun'}<circle cx="8" cy="8" r="3"/><path d="M8 1v2m0 10v2M1 8h2m10 0h2M3 3l1.4 1.4m7.2 7.2L13 13m0-10-1.4 1.4m-7.2 7.2L3 13"/>
  {/if}
</svg>
