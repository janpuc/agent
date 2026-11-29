<script lang="ts">
  import { attentionClass, timeLabel } from './state';
  import type { Snapshot } from './types';

  // What this conversation is waiting on, pinned above its composer, so opening a decision from
  // Needs you shows the question beside the place to answer it.
  let { snapshot, conversationId }: { snapshot: Snapshot; conversationId: string } = $props();
  let item = $derived(snapshot.attention.find(item => item.conversationId === conversationId && item.kind !== 'ready'));
</script>

{#if item}
  <aside class="decision-note" class:blocker={item.kind === 'blocker'} aria-label={item.label}>
    <p class="spread"><span class={'status ' + attentionClass[item.kind]}>{item.label}</span><time class="meta" datetime={item.at}>{timeLabel(item.at)}</time></p>
    <p class="body-sm decision-text">{item.title}</p>
    <p class="meta">Answer below. The agent reads it at its next idle point.</p>
  </aside>
{/if}
