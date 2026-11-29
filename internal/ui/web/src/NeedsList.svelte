<script lang="ts">
  import { attentionClass, dayLabel, openSource, timeLabel } from './state';
  import { triageLabel } from './attention';
  import type { Snapshot } from './types';

  // The Needs you list, shared by the phone shell and the wide page. idPrefix keeps the element ids
  // of the two copies apart, so returning to the list refocuses the item in the visible copy.
  let { snapshot, idPrefix }: { snapshot: Snapshot; idPrefix: string } = $props();
  const groups = [{kind:'blocker', title:'Blocked'}, {kind:'decision', title:'Decisions'}, {kind:'ready', title:'Replies to read'}] as const;
  let triage = $derived(triageLabel(snapshot.attention));
</script>

<p class="eyebrow">{dayLabel(snapshot.observedAt)}</p>
{#if triage}<p class="muted body-sm">{triage}.</p>
{:else if !snapshot.attention.length}<p class="meta">Nothing needs your attention right now.</p>{/if}
{#each groups as group (group.kind)}
  {@const items = snapshot.attention.filter(item => item.kind === group.kind).sort((a,b) => a.at.localeCompare(b.at))}
  {#if items.length}<p class="section-label">{group.title}</p>{/if}
  {#each items as item (item.id)}
    <button id={idPrefix + item.id} class="attention" class:blocker={item.kind === 'blocker'} class:lead={item.kind === 'decision'} type="button" onclick={() => openSource(item)}>
      <span class="spread"><span class={'status ' + attentionClass[item.kind]}>{item.label}</span><time class="meta" datetime={item.at}>{timeLabel(item.at)}</time></span>
      <span class="headline">{item.title}</span>
      <span class="meta">{item.subtitle}</span>
    </button>
  {/each}
{/each}
