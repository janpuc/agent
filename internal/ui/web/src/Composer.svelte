<script lang="ts">
  import { live, rooms, sendChatMessage, sentByRoom } from './api';
  import { drafts, openDialog, previewReceipts, href, timeLabel } from './state';
  let { id, title, mode, session, queued = 0, task = true, projectSheet = true, working = false }: {
    id: string; title: string; mode: 'phone' | 'work' | 'side' | 'terminal'; session?: string; queued?: number;
    task?: boolean; projectSheet?: boolean; working?: boolean;
  } = $props();
  const hints = { phone: 'Add a follow-up', work: 'Message the project', side: 'Leave a note for this task', terminal: 'Ask about this session' };
  let receiptKey = $derived('compose-' + id);
  let targetLabel = $derived(id.includes('__') ? id.slice(id.lastIndexOf('__') + 2) : title);
  let scope = $derived(mode === 'terminal' ? 'Session ' + session : queued ? `${queued}\u00a0queued` : mode === 'side' || (mode === 'phone' && task) ? 'Task draft' : 'Project draft');

  let steer = $state(false);
  // Steering needs a running turn, so it is offered only while the target is working.
  let steering = $derived(steer && working);
  let sending = $state(false);
  let draftText = $derived($drafts[id] ?? '');
  let localSent = $derived($sentByRoom[id] ?? []);
  // Show any server-known pending queued receipts that are not already in localSent (e.g. after reload).
  let persistedQueued = $derived.by(() => {
    const known = new Set(localSent.map(s => s.actionId));
    return ($rooms[id]?.page.receipts ?? []).filter(r => r.status === 'queued' && !known.has(r.id));
  });

  function preview() {
    previewReceipts.update(old => ({ ...old, [receiptKey]: true }));
  }

  // The draft grows with its text up to the CSS max height, then scrolls.
  function grow(node: HTMLTextAreaElement, _text: string) {
    const fit = () => {
      node.style.height = 'auto';
      node.style.height = node.scrollHeight + 'px';
    };
    fit();
    return { update: fit };
  }

  async function submit() {
    if (sending || !draftText.trim()) return;
    const text = draftText;
    const useSteer = steering;
    sending = true;
    drafts.update(old => ({ ...old, [id]: '' }));
    const res = await sendChatMessage(id, text, useSteer);
    sending = false;
    if (res.status === 'failed' && !res.retryable) {
      // Restore draft if the server refused before queueing (e.g. invalid input).
      drafts.update(old => old[id] ? old : { ...old, [id]: text });
    }
  }

  async function retry(actionId: string, text: string, useSteer: boolean) {
    if (sending) return;
    sending = true;
    await sendChatMessage(id, text, useSteer, actionId);
    sending = false;
  }
</script>

{#if $live}
<footer class="composer">
  {#if localSent.length || persistedQueued.length}
    <div class="delivery-list" role="status" aria-live="polite">
      {#each persistedQueued as r (r.id)}
        <div class="delivery-row">
          <span class="status wait">Queued</span>
          <span class="meta truncate">{r.steer ? 'Steer message waiting for agent' : 'Message waiting for agent'}</span>
          {#if r.at}<time class="meta mono" datetime={r.at}>{timeLabel(r.at)}</time>{/if}
        </div>
      {/each}
      {#each localSent.slice(-3) as item (item.actionId)}
        <div class="delivery-row">
          {#if item.status === 'sending'}
            <span class="status">Sending</span>
          {:else if item.status === 'queued'}
            <span class="status wait">Queued</span>
          {:else if item.status === 'delivered'}
            <span class="status pass">Delivered</span>
          {:else if item.status === 'uncertain'}
            <span class="status block">Uncertain</span>
          {:else}
            <span class="status block">Failed</span>
          {/if}
          <span class="meta truncate" title={item.reason || item.text}>
            {#if item.reason}{item.reason}{:else if item.status === 'delivered'}{item.steer ? 'Steer delivered to agent' : 'Delivered to agent'}{:else if item.status === 'queued'}{item.steer ? 'Queued to steer' : 'Queued for agent'}{:else}{item.text}{/if}
          </span>
          {#if item.status === 'failed' && item.retryable}
            <button type="button" class="btn quiet sm xs" disabled={sending} onclick={() => retry(item.actionId, item.text, item.steer)}>Retry</button>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
  <!-- On phone the chat header already names the target, so the draft and its buttons share one row. -->
  {#if mode !== 'phone'}
    <div class="composer-meta">
      <span class="meta meta-pairs"><span>To: {targetLabel}</span><span>{steering ? 'Steer running turn' : 'Next idle point'}</span></span>
    </div>
  {/if}
  <div class="composer-tray" class:inline={mode === 'phone'}>
    <label class="sr-only" for={'draft-' + mode}>Message for {targetLabel}</label>
    <textarea id={'draft-' + mode} use:grow={draftText} placeholder={steering ? 'Steer the running turn' : 'Message ' + targetLabel} value={draftText} oninput={e => {
      const text = e.currentTarget.value;
      drafts.update(old => ({ ...old, [id]: text }));
    }} onkeydown={e => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key === 'Enter' && !e.isComposing) {
        e.preventDefault();
        void submit();
      }
    }}></textarea>
    <div class="composer-bar">
      <div class="composer-tools">
        {#if working}
          <button type="button" class="btn quiet sm xs steer-toggle" aria-pressed={steer} onclick={() => steer = !steer}>
            {steer ? 'Steer on' : 'Steer'}
          </button>
        {/if}
      </div>
      <button type="button" class="btn primary sm" aria-keyshortcuts="Meta+Enter Control+Enter" disabled={sending || !draftText.trim()} onclick={() => void submit()}>
        {sending ? 'Sending' : steering ? 'Steer' : 'Send'} <kbd class="desktop-key" aria-hidden="true">⌘↵</kbd>
      </button>
    </div>
  </div>
</footer>
{:else}
<footer class="composer">
  <div class="composer-meta">
    <span class="meta meta-pairs"><span>To: {title}</span><span>{scope}</span></span>
    {#if mode === 'phone'}
      {#if projectSheet}<button type="button" class="btn quiet sm xs" onclick={() => openDialog('project-sheet')}>Project</button>
      {:else}<a class="btn quiet sm xs" href={href('projects')}>Projects</a>{/if}
    {:else if mode === 'work'}
      <a class="btn quiet sm xs" href={href('board')}>Project board</a>
    {/if}
  </div>
  <div class="composer-tray">
    <label class="sr-only" for={'draft-' + mode}>Draft for {title}</label>
    <textarea id={'draft-' + mode} use:grow={$drafts[id] ?? ''} placeholder={hints[mode]} value={$drafts[id] ?? ''} oninput={e => {
      const text = e.currentTarget.value;
      drafts.update(old => ({ ...old, [id]: text }));
    }} onkeydown={e => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key === 'Enter' && !e.isComposing) { e.preventDefault(); preview(); }
    }}></textarea>
    <div class="composer-bar">
      {#if mode === 'phone'}
        <div class="composer-tools">
          <button type="button" class="tool-btn mono" aria-label="Slash commands" onclick={() => openDialog('slash')}>/</button>
          <button type="button" class="tool-btn mono" aria-label="Mention a file, task or project" onclick={() => openDialog('mentions')}>@</button>
          <button type="button" class="tool-btn" onclick={() => openDialog('attachments')}>Attach</button>
        </div>
      {:else if mode === 'work'}
        <div class="composer-tools">
          <button type="button" class="tool-btn" aria-keyshortcuts="Meta+K Control+K" onclick={() => openDialog('palette')}>Commands <kbd aria-hidden="true">⌘K</kbd></button>
        </div>
      {:else}
        <span class="meta">{mode === 'side' ? 'Next idle point' : 'Snapshot mode'}</span>
      {/if}
      <button type="button" class="btn primary sm" aria-keyshortcuts="Meta+Enter Control+Enter" title="Fixture preview. This does not deliver anything." onclick={preview}>
        {mode === 'work' ? 'Send' : mode === 'phone' ? 'Queue' : 'Queue follow-up'} <kbd class="desktop-key" aria-hidden="true">⌘↵</kbd>
      </button>
    </div>
  </div>
  {#if $previewReceipts[receiptKey]}<p role="status" class="receipt">Fixture only. Nothing was sent to {title}.</p>{/if}
</footer>
{/if}
