<script lang="ts">
  import { live } from './api';
  import type { ConversationSource } from './api';
  let { source, loaded, exact, retry }: {
    source: ConversationSource; loaded: boolean; exact: boolean; retry: () => void;
  } = $props();
</script>

{#if source === 'loading' && (!loaded || exact)}
  <p class="meta" role="status">{loaded ? 'Finding the source turn' : 'Loading conversation'}</p>
{:else if source === 'unavailable'}
  <div class="stack-xs">
    <p class="meta" role="status"><strong>Stale source</strong>: {loaded ? 'The source turn could not be loaded.' : $live ? 'This conversation could not be loaded.' : 'This fixture conversation couldn’t be loaded. It may be missing or the local server may be unreachable.'}</p>
    <div><button type="button" class="btn sm" onclick={retry}>Retry source</button></div>
  </div>
{:else if source === 'missing-turn'}
  <p class="meta" role="status">The linked turn isn’t available in this timeline.</p>
{/if}
