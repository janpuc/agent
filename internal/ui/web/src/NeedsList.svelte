<script lang="ts">
  import { answeredByRoom, isAttentionAnswered, rooms, sentByRoom } from './api';
  import { attentionClass, dayLabel, openSource, timeLabel } from './state';
  import { triageLabel } from './attention';
  import type { Attention, Snapshot } from './types';

  // The Needs you list, shared by the phone shell and the wide page. idPrefix keeps the element ids
  // of the two copies apart, so returning to the list refocuses the item in the visible copy.
  let { snapshot, idPrefix }: { snapshot: Snapshot; idPrefix: string } = $props();
  const groups = [{kind:'blocker', title:'Blocked'}, {kind:'decision', title:'Decisions'}, {kind:'ready', title:'Replies to read'}] as const;
  function answered(item: Attention): boolean {
    return item.kind !== 'ready' && isAttentionAnswered(item.conversationId, item.at, $answeredByRoom, $sentByRoom, $rooms);
  }
  let triage = $derived(triageLabel(snapshot.attention.filter(item => !answered(item))));
</script>

<p class="eyebrow">{dayLabel(snapshot.observedAt)}</p>
{#if triage}<p class="muted body-sm">{triage}.</p>
{:else if !snapshot.attention.length}<p class="meta">Nothing needs your attention right now.</p>
{:else}<p class="meta">All open items have answers queued for the agent.</p>{/if}
{#each groups as group (group.kind)}
  {@const items = snapshot.attention
    .filter(item => item.kind === group.kind)
    .map(item => ({ item, isAnswered: answered(item) }))
    .sort((a, b) => Number(a.isAnswered) - Number(b.isAnswered) || a.item.at.localeCompare(b.item.at))}
  {#if items.length}<p class="section-label">{group.title}</p>{/if}
  {#each items as { item, isAnswered } (item.id)}
    <button id={idPrefix + item.id} class="attention" class:blocker={item.kind === 'blocker' && !isAnswered} class:lead={item.kind === 'decision' && !isAnswered} class:answered={isAnswered} type="button" onclick={() => openSource(item)}>
      <span class="spread"><span class={'status ' + (isAnswered ? 'pass' : attentionClass[item.kind])}>{isAnswered ? 'Answer sent, waiting for the agent' : item.label}</span><time class="meta" datetime={item.at}>{timeLabel(item.at)}</time></span>
      <span class="headline">{item.title}</span>
      <span class="meta">{item.subtitle}</span>
    </button>
  {/each}
{/each}
