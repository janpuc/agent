<script lang="ts">
  import { live } from './api';
  import { drafts, openDialog, previewReceipts, href } from './state';
  let { id, title, mode, session, queued = 0, task = true, projectSheet = true }: {
    id: string; title: string; mode: 'phone' | 'work' | 'side' | 'terminal'; session?: string; queued?: number;
    task?: boolean; projectSheet?: boolean;
  } = $props();
  const hints = { phone: 'Add a follow-up', work: 'Ask Workbench about the review', side: 'Leave a note for this task', terminal: 'Ask about the snapshot' };
  let receiptKey = $derived('compose-' + id);
  let scope = $derived(mode === 'terminal' ? 'Session ' + session : queued ? `${queued}\u00a0queued` : mode === 'side' || (mode === 'phone' && task) ? 'Task draft' : 'Project draft');
  function preview() {
    previewReceipts.update(old => ({...old, [receiptKey]: true}));
  }
</script>

{#if $live}
<footer class="composer">
  <p class="meta">Read only. Reply from the {mode === 'side' || (mode === 'phone' && task) ? 'task’s' : 'project’s'} Rex tab.</p>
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
    <textarea id={'draft-' + mode} placeholder={hints[mode]} value={$drafts[id] ?? ''} oninput={e => {
      const text = e.currentTarget.value;
      drafts.update(old => ({...old, [id]: text}));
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
