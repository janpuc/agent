<script lang="ts">
  import Markdown from './Markdown.svelte';
  import { discardSent, sendChatMessage, sentByRoom } from './api';
  import { timeLabel } from './state';
  import type { Message, Receipt, SentItem } from './types';

  let { roomId, items = [], receipts = [] }: {
    roomId: string; items?: readonly Message[]; receipts?: readonly Receipt[];
  } = $props();

  let retryingId = $state<string | undefined>();

  function inSessionLog(item: SentItem): boolean {
    if (item.status !== 'delivered') return false;
    const sentAt = Date.parse(item.at);
    const trimmed = item.text.trim();
    return items.some(m =>
      m.role === 'user' &&
      m.markdown.trim() === trimmed &&
      (Number.isNaN(sentAt) || Number.isNaN(Date.parse(m.at)) || Date.parse(m.at) >= sentAt - 10_000)
    );
  }

  let visibleSent = $derived(($sentByRoom[roomId] ?? []).filter(item => !inSessionLog(item)));
  let remoteQueued = $derived.by(() => {
    const known = new Set(($sentByRoom[roomId] ?? []).map(s => s.actionId));
    return receipts.filter(r => r.status === 'queued' && !known.has(r.id));
  });

  function stateLabel(item: SentItem): string {
    switch (item.status) {
      case 'sending': return 'Sending';
      case 'queued': return item.steer ? 'Sent as an interrupt, waiting for the agent' : 'Queued for the agent';
      case 'delivered': return 'Delivered';
      case 'uncertain': return 'Uncertain';
      case 'failed': return 'Failed';
    }
  }

  function stateClass(item: SentItem): string {
    if (item.status === 'queued') return 'wait';
    if (item.status === 'delivered') return 'pass';
    if (item.status === 'failed' || item.status === 'uncertain') return 'block';
    return '';
  }

  async function retry(item: SentItem) {
    if (retryingId) return;
    retryingId = item.actionId;
    await sendChatMessage(roomId, item.text, item.steer, item.actionId);
    retryingId = undefined;
  }
</script>

{#each remoteQueued as r (r.id)}
  <article class="message user outgoing" aria-label="Queued message">
    <p class="prose">{r.steer ? 'Interrupt sent from another session.' : 'Message queued from another session.'}</p>
    <div class="outgoing-meta">
      <span class="status wait">{r.steer ? 'Sent as an interrupt, waiting for the agent' : 'Queued for the agent'}</span>
      {#if r.at}<time class="meta" datetime={r.at}>{timeLabel(r.at)}</time>{/if}
    </div>
  </article>
{/each}

{#each visibleSent as item (item.actionId)}
  <article class="message user outgoing" class:outgoing-failed={item.status === 'failed' || item.status === 'uncertain'} data-outgoing-id={item.actionId}>
    <Markdown text={item.text}/>
    <div class="outgoing-meta" role="status" aria-live="polite">
      <span class={'status ' + stateClass(item)}>{stateLabel(item)}</span>
      {#if item.at}<time class="meta" datetime={item.at}>{timeLabel(item.at)}</time>{/if}
    </div>
    {#if item.reason}<p class="outgoing-reason meta">{item.reason}</p>{/if}
    {#if item.status === 'failed' || item.status === 'uncertain'}
      <div class="outgoing-actions">
        {#if item.status === 'failed' && item.retryable}
          <button type="button" class="btn sm xs" disabled={retryingId === item.actionId} onclick={() => void retry(item)}>Retry</button>
        {/if}
        <button type="button" class="btn quiet sm xs" disabled={retryingId === item.actionId} onclick={() => discardSent(roomId, item.actionId)}>Discard</button>
      </div>
    {/if}
  </article>
{/each}
