<script lang="ts">
  import Icon from './Icon.svelte';
  import { createScratch, createTask, snapshot } from '../api';
  import { actionModal, navigate, showToast } from '../state';

  let slug = $state('');
  let brief = $state('');
  let model = $state('');
  let projectId = $state('');
  let busy = $state(false);
  let err = $state('');

  const modal = $derived($actionModal);
  const projectList = $derived($snapshot?.projects ?? []);

  $effect(() => {
    if (modal.kind === 'new-task') {
      projectId = modal.projectId || projectList[0]?.id || 'dotfiles';
      slug = '';
      brief = '';
      model = '';
      err = '';
    } else if (modal.kind === 'scratch') {
      slug = '';
      brief = '';
      err = '';
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy) return;
    err = '';
    if (!brief.trim()) {
      err = 'Write a short brief first.';
      return;
    }
    busy = true;
    if (modal.kind === 'new-task') {
      const cleanSlug = slug.trim().toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, '');
      if (!cleanSlug) {
        err = 'Give the task a short slug (letters, digits, hyphens).';
        busy = false;
        return;
      }
      const res = await createTask(projectId, cleanSlug, brief.trim(), model || undefined);
      busy = false;
      if (res.ok) {
        actionModal.set({ kind: 'closed' });
        showToast(`Opened task ${cleanSlug}`, 'ok');
        navigate({ screen: 'chat', conversationId: `${projectId}__${cleanSlug}` });
      } else {
        err = res.message;
      }
    } else if (modal.kind === 'scratch') {
      const cleanSlug = slug.trim().toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, '');
      const res = await createScratch(brief.trim(), cleanSlug || undefined);
      busy = false;
      if (res.ok) {
        actionModal.set({ kind: 'closed' });
        showToast('Scratch task started', 'ok');
        const createdSlug = (res.response?.receipt?.fields?.task as string | undefined) || cleanSlug;
        if (createdSlug) {
          navigate({ screen: 'chat', conversationId: `scratch__${createdSlug}` });
        }
      } else {
        err = res.message;
      }
    }
  }
</script>

{#if modal.kind !== 'closed'}
  <div class="modal-backdrop" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) actionModal.set({ kind: 'closed' }); }}>
    <div class="modal-card" role="dialog" aria-modal="true" aria-label={modal.kind === 'new-task' ? 'New task' : 'Quick scratch'}>
    <form onsubmit={submit}>
      <div class="modal-head">
        <h2>{modal.kind === 'new-task' ? 'New task' : 'Quick scratch'}</h2>
        <button type="button" class="btn icon sm" aria-label="Close" onclick={() => actionModal.set({ kind: 'closed' })}>
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="modal-body">
        {#if modal.kind === 'new-task'}
          <div class="field">
            <label for="task-proj">Project</label>
            <select id="task-proj" bind:value={projectId}>
              {#each projectList as p (p.id)}
                <option value={p.id}>{p.title}</option>
              {/each}
            </select>
          </div>
          <div class="field">
            <label for="task-slug">Task slug</label>
            <input id="task-slug" type="text" placeholder="e.g. fix-ingress" bind:value={slug} />
          </div>
          <div class="field">
            <label for="task-model">Model (optional)</label>
            <select id="task-model" bind:value={model}>
              <option value="">Project default</option>
              <option value="google-ai-ultra/gemini-4-neon:high">Gemini 4 Neon (official)</option>
              <option value="claude-bridge/claude-sonnet-5-5:high">Claude Sonnet 5.5</option>
              <option value="openai/gpt-6.2-sol:high">GPT-6.2 Sol</option>
              <option value="alibaba/deepseek-v4.1-flash:medium">DeepSeek V4.1 Flash</option>
            </select>
          </div>
        {:else}
          <div class="field">
            <label for="scratch-slug">Slug (optional)</label>
            <input id="scratch-slug" type="text" placeholder="auto-generated if blank" bind:value={slug} />
          </div>
        {/if}

        <div class="field">
          <label for="action-brief">Brief</label>
          <!-- svelte-ignore a11y_autofocus -->
          <textarea id="action-brief" rows="4" autofocus placeholder="Describe the goal and how done is checked" bind:value={brief}></textarea>
        </div>

        {#if err}
          <span class="pill danger">{err}</span>
        {/if}
      </div>
      <div class="modal-foot">
        <button type="button" class="btn" onclick={() => actionModal.set({ kind: 'closed' })}>Cancel</button>
        <button type="submit" class="btn primary" disabled={busy}>
          {busy ? 'Starting' : modal.kind === 'new-task' ? 'Open task' : 'Start scratch'}
        </button>
      </div>
    </form>
    </div>
  </div>
{/if}
