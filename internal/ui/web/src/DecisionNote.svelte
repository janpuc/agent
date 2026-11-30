<script lang="ts">
  import { answeredByRoom, isAttentionAnswered, rooms, sentByRoom } from './api';
  import { attentionClass, timeLabel } from './state';
  import type { Snapshot } from './types';

  // What this conversation is waiting on, pinned above its composer, so opening a decision from
  // Needs you shows the question beside the place to answer it.
  let { snapshot, conversationId }: { snapshot: Snapshot; conversationId: string } = $props();
  let item = $derived(snapshot.attention.find(item => item.conversationId === conversationId && item.kind !== 'ready'));
  let answered = $derived(!!item && isAttentionAnswered(conversationId, item.at, $answeredByRoom, $sentByRoom, $rooms));
</script>

{#if item}
  <aside class="decision-note" class:blocker={item.kind === 'blocker' && !answered} class:answered={answered} aria-label={answered ? 'Answer sent' : item.label}>
    <p class="spread"><span class={'status ' + (answered ? 'pass' : attentionClass[item.kind])}>{answered ? 'Answer sent' : item.label}</span><time class="meta" datetime={item.at}>{timeLabel(item.at)}</time></p>
    <p class="body-sm decision-text">{item.title}</p>
    <p class="meta">{answered ? 'Answer sent, waiting for the agent.' : 'Answer below. The agent reads it at its next idle point.'}</p>
  </aside>
{/if}
