<script lang="ts">
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import { formatClock } from '../format';
  import { showToast } from '../state';
  import type { Message } from '../types';

  let {
    message,
    speaker,
    highlighted = false,
  }: {
    message: Message;
    speaker: string;
    highlighted?: boolean;
  } = $props();

  let toolsExpanded = $state(false);
  let copied = $state(false);

  const totalToolCalls = $derived(
    (message.tools ?? []).reduce((sum, t) => sum + t.count, 0)
  );
  const toolSummary = $derived(
    (message.tools ?? []).map((t) => t.name).slice(0, 4).join(', ')
  );

  function copyTurn() {
    navigator.clipboard?.writeText(message.markdown).then(() => {
      copied = true;
      showToast('Reply copied', 'ok');
      setTimeout(() => { copied = false; }, 1600);
    }).catch(() => {});
  }
</script>

{#if message.role === 'user'}
  <div class="msg-user-wrap" id="msg-{message.id}">
    <div class="msg-user-bubble">{message.markdown}</div>
    {#if message.at}
      <div class="msg-user-meta nums">{formatClock(message.at)}</div>
    {/if}
  </div>
{:else if message.role === 'system'}
  <details class="msg-system" id="msg-{message.id}">
    <summary>
      <span class="truncate">{message.heading || 'System event'}</span>
      <span class="msg-time">{formatClock(message.at)}</span>
    </summary>
    <div class="msg-system-body">
      <Markdown text={message.markdown} />
    </div>
  </details>
{:else}
  <article class="msg-agent" class:highlight={highlighted} id="msg-{message.id}">
    <div class="msg-agent-head">
      <div class="msg-agent-who">
        <span class="msg-avatar">{speaker.slice(0, 2)}</span>
        <span>{speaker}</span>
        {#if message.at}
          <span class="msg-time">{formatClock(message.at)}</span>
        {/if}
      </div>
      <button type="button" class="btn icon sm msg-copy-btn" title="Copy reply" aria-label="Copy reply" onclick={copyTurn}>
        <Icon name={copied ? 'check' : 'copy'} size={14} />
      </button>
    </div>

    {#if message.tools && message.tools.length > 0}
      <div class="tool-trace">
        <button type="button" class="tool-pill" onclick={() => { toolsExpanded = !toolsExpanded; }}>
          <Icon name="wrench" size={12} />
          <span class="nums">{totalToolCalls} {totalToolCalls === 1 ? 'step' : 'steps'}</span>
          <span class="mono">{toolSummary}</span>
          <Icon name={toolsExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
        </button>
        {#if toolsExpanded}
          <div class="tool-detail">
            {#each message.tools as step (step.name)}
              <span>{step.name}{step.count > 1 ? ` x${step.count}` : ''}</span>
            {/each}
          </div>
        {/if}
      </div>
    {/if}

    <Markdown text={message.markdown} />
  </article>
{/if}
