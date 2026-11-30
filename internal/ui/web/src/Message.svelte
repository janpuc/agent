<script lang="ts">
  import Icon from './Icon.svelte';
  import { focus, projects } from './api';
  import Markdown from './Markdown.svelte';
  import { countLabel, href, messageActions, openDialog, previewReceipts, route, timeLabel } from './state';
  import type { Message } from './types';

  let { message, surface, conversationId, context, sender }: {
    message: Message; surface: 'phone' | 'work' | 'side' | 'terminal'; conversationId: string; context?: string; sender?: string;
  } = $props();
  let senderLabel = $derived(sender || (conversationId.includes('__') ? conversationId.slice(conversationId.indexOf('__') + 2) : (context || conversationId)) || 'Agent');
  let anchor = $derived(surface + '-' + message.id);
  let isJumpTarget = $derived(!!$route.messageId && $route.messageId === message.id);
  let receipt = $derived('decision-' + (message.decision?.messageId ?? message.id));
  let toolStats = $derived.by(() => {
    const evidence = message.evidence;
    if (!evidence) return [];
    return [
      `${evidence.passed}\u00a0passed`,
      ...(surface === 'work' ? [countLabel(evidence.files.length, 'file')] : []),
      `${evidence.durationMs / 1000}\u00a0s`
    ];
  });
  let related = $derived($projects[context ?? $focus.project]?.tasks.find(task => task.id === message.relatedTaskId));
</script>

{#if message.decision}
  {@const decision = message.decision}
  <article class="message decision" class:jump-target={isJumpTarget} id={anchor} tabindex="-1">
    <div class="spread">
      <span class="status wait">{surface === 'side' ? 'Decision' : decision.status}</span>
      <time class="meta" datetime={message.at}>{timeLabel(message.at)}</time>
    </div>
    <h3>{decision.title}</h3>
    <p>{decision.consequence}</p>
    {#if surface === 'phone'}<p class="meta">Source: {decision.source}</p>{/if}
    <div class="row mt-1">
      {#if surface === 'work'}
        <a class="btn primary sm" href={href('parallel', decision.conversationId, decision.messageId)}>Open exact source</a>
        <a class="btn sm" href={href('review')}>Inspect diff</a>
      {:else}
        <button type="button" class="btn primary sm" onclick={() => previewReceipts.update(old => ({...old, [receipt]: true}))}>{decision.action}</button>
        {#if surface === 'phone'}
          <button type="button" class="btn sm" onclick={() => openDialog('reply')}>Reply with context</button>
        {/if}
      {/if}
    </div>
    {#if $previewReceipts[receipt]}
      <p class="receipt" role="status">Fixture receipt: queued, not yet observed. No message was sent.</p>
    {/if}
  </article>
{:else if message.role === 'user'}
  <article class="message user" class:jump-target={isJumpTarget} id={anchor} tabindex="-1">
    <Markdown text={message.markdown} />
    {#if message.attachment && surface === 'phone'}
      <svg class="fixture-image" viewBox="0 0 210 52" role="img" aria-label="Synthetic attachment showing a terminal status strip">
        <rect x="0.5" y="0.5" width="209" height="51" rx="8" fill="var(--bg-terminal)" stroke="var(--line-strong)"/>
        <rect x="12" y="11" width="11" height="11" rx="3" fill="var(--accent)"/>
        <rect x="30" y="14" width="71" height="5" rx="2.5" fill="#8A93A6"/>
        <circle cx="191" cy="16.5" r="3.5" fill="#3DD68C"/>
        <path d="M13 32h146" stroke="#31BA73" stroke-width="3" stroke-linecap="round"/>
        <path d="M13 41h114" stroke="#535C6D" stroke-width="3" stroke-linecap="round"/>
      </svg>
      <span class="filechip"><span>{message.attachment.name}</span><span class="muted">fixture</span></span>
    {/if}
    {#if message.at}<time class="meta user-time" datetime={message.at}>{timeLabel(message.at)}</time>{/if}
  </article>
{:else if message.role === 'system' && message.heading}
  <details class="message card system-turn" class:jump-target={isJumpTarget} id={anchor} tabindex="-1">
    <summary><span class="byline"><span>{message.heading}</span><time datetime={message.at}>{timeLabel(message.at)}</time></span></summary>
    <div class="system-body"><Markdown text={message.markdown}/></div>
  </details>
{:else if message.role === 'system'}
  <article class="message card" class:jump-target={isJumpTarget} id={anchor} tabindex="-1">
    <p class="byline">Session note <time datetime={message.at}>{timeLabel(message.at)}</time></p>
    <p class="muted body-xs">{message.markdown}</p>
  </article>
{:else}
  <article class="message" class:jump-target={isJumpTarget} id={anchor} tabindex="-1">
    <p class="byline"><span>{senderLabel}</span><time datetime={message.at}>{timeLabel(message.at)}</time></p>
    {#if message.heading}<h2 class="turn-heading">{message.heading}</h2>{/if}
    <Markdown text={message.markdown}/>
    {#if message.evidence && surface !== 'side'}
      {@const evidence = message.evidence}
      {#snippet toolTitle()}
        <span class="status pass" aria-hidden="true"></span>
        <span class="tool-title">{evidence.title}</span>
        <span class="tool-summary meta-pairs" title={toolStats.join(', ')}>{#each toolStats as stat}<span>{stat}</span>{/each}</span>
      {/snippet}
      {#if surface === 'work'}
        <div class="tool-card"><div class="tool-bar static">
          {@render toolTitle()}
          <span class="tool-end">
            <a class="btn sm" href={href('review', $focus.main, evidence.diffId)}>Diff</a>
            <a class="btn quiet sm" href={href('parallel')}>Task chat</a>
          </span>
        </div></div>
      {:else}
        <details class="tool-card">
          <summary>{@render toolTitle()}<span class="tool-end tool-chevron"><Icon name="chevron"/></span></summary>
          <div class="tool-body">
            <p class="meta">{countLabel(evidence.files.length, 'file')} changed: {#each evidence.files as file, index (file)}{index ? ' and ' : ''}<code>{file}</code>{/each}</p>
            <a class="btn sm" href={href('review', $focus.main, evidence.diffId)}>Open turn diff</a>
          </div>
        </details>
      {/if}
      <div class="quiet-details">
        {#if surface === 'phone'}
          <details><summary>Thinking summary</summary><div class="disclosure-body">{evidence.thinking}</div></details>
          <details><summary>Subagent tree</summary><div class="disclosure-body">{evidence.subagents}</div></details>
        {/if}
        <details>
          <summary>Turn details</summary>
          <div class="disclosure-body">
            <p class="meta meta-pairs"><strong>{evidence.usage.model}</strong><span>{countLabel(evidence.usage.inputTokens, 'input token')}</span><span>{countLabel(evidence.usage.outputTokens, 'output token')}</span><span>Seat cost unavailable</span></p>
            <button type="button" class="btn sm" onclick={() => {
              messageActions.set({ message, conversationId });
              openDialog('actions');
            }}>Message actions</button>
          </div>
        </details>
      </div>
    {/if}
    {#if message.note}
      <div class="card"><h3>{message.note.title}</h3><p class="muted body-sm">{message.note.body}</p></div>
    {/if}
    {#if message.relatedTaskId && surface === 'phone'}
      <div class="card">
        <div class="spread"><span class="eyebrow">Related task</span><span class="meta mono">{message.relatedTaskId}</span></div>
        {#if related}<h3>{related.title}</h3><p class="meta">{related.summary}</p>{/if}
        <div class="mt-1"><a class="btn sm" href={href('board')}>Open task board</a></div>
      </div>
      <p class="meta">Showing complete turns only</p>
    {/if}
  </article>
{/if}
