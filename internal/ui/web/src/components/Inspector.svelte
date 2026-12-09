<script lang="ts">
  import Icon from './Icon.svelte';
  import {
    closeTask,
    diffsByProject,
    loadDiffs,
    loadNote,
    loadProject,
    openProject,
    restartProject,
    restartTask,
  } from '../api';
  import {
    actionModal,
    activeNote,
    inspectorOpen,
    inspectorTab,
    navigate,
    showToast,
  } from '../state';
  import { formatClock } from '../format';
  import type { ProjectDetail } from '../types';

  let {
    projectId,
    taskId,
    detail,
  }: {
    projectId: string;
    taskId?: string;
    detail?: ProjectDetail;
  } = $props();

  let loadingDiffs = $state(false);
  let loadingNoteId = $state('');
  let closedExpanded = $state(false);
  let dragStartY = 0;

  function closeIfMobile() {
    if (typeof window !== 'undefined' && window.innerWidth < 768) {
      inspectorOpen.set(false);
    }
  }

  function onSheetTouchStart(e: TouchEvent) {
    dragStartY = e.touches[0]?.clientY ?? 0;
  }

  function onSheetTouchEnd(e: TouchEvent) {
    const endY = e.changedTouches[0]?.clientY ?? 0;
    if (dragStartY > 0 && endY - dragStartY > 64) {
      inspectorOpen.set(false);
    }
    dragStartY = 0;
  }

  const openTasks = $derived((detail?.tasks ?? []).filter((t) => t.column !== 'closed'));
  const closedTasks = $derived((detail?.tasks ?? []).filter((t) => t.column === 'closed'));
  const notes = $derived(detail?.notes ?? []);
  const requests = $derived(detail?.requests ?? []);
  const members = $derived(detail?.members ?? []);
  const diffs = $derived($diffsByProject[projectId] ?? []);

  $effect(() => {
    if ($inspectorTab === 'diffs' && projectId && !$diffsByProject[projectId]) {
      void fetchDiffs();
    }
  });

  async function fetchDiffs() {
    loadingDiffs = true;
    await loadDiffs(projectId);
    loadingDiffs = false;
  }

  async function openNoteDoc(noteId: string, noteTitle: string) {
    loadingNoteId = noteId;
    const notePath = noteId.startsWith('notes/') ? noteId : noteTitle;
    const full = await loadNote(projectId, notePath);
    loadingNoteId = '';
    if (full) {
      activeNote.set({ projectId, note: full });
    } else {
      const fallback = notes.find((n) => n.id === noteId);
      if (fallback) activeNote.set({ projectId, note: fallback });
    }
  }

  async function onCloseTask(tid: string) {
    const res = await closeTask(projectId, tid);
    showToast(res.ok ? `Close requested for ${tid}` : res.message, res.ok ? 'ok' : 'err');
  }

  async function onRestartTask(tid: string) {
    const res = await restartTask(projectId, tid);
    showToast(res.ok ? `Restarting ${tid}` : res.message, res.ok ? 'ok' : 'err');
  }

  async function onRestartProject() {
    const res = detail?.project.status === 'stopped' ? await openProject(projectId) : await restartProject(projectId);
    showToast(res.ok ? 'Project restart requested' : res.message, res.ok ? 'ok' : 'err');
    void loadProject(projectId);
  }
</script>

{#snippet inspectorBody()}
  <div class="inspector-tabs">
    <button type="button" class="seg-tab" class:active={$inspectorTab === 'tasks'} onclick={() => inspectorTab.set('tasks')}>
      Tasks ({openTasks.length})
    </button>
    <button type="button" class="seg-tab" class:active={$inspectorTab === 'notes'} onclick={() => inspectorTab.set('notes')}>
      Notes
    </button>
    <button type="button" class="seg-tab" class:active={$inspectorTab === 'diffs'} onclick={() => inspectorTab.set('diffs')}>
      Diffs
    </button>
    <button type="button" class="seg-tab" class:active={$inspectorTab === 'inbox'} onclick={() => inspectorTab.set('inbox')}>
      Inbox
    </button>
  </div>

  <div class="inspector-scroll">
    {#if $inspectorTab === 'tasks'}
      <div class="insp-card-head">
        <span class="insp-card-sub nums">{openTasks.length} of {detail?.taskLimit ?? 4} task slots</span>
        <div class="head-actions">
          <button type="button" class="btn subtle sm" onclick={onRestartProject} title="Restart project session">
            <Icon name="refresh" size={13} />
          </button>
          <button type="button" class="btn primary sm" onclick={() => { closeIfMobile(); actionModal.set({ kind: 'new-task', projectId }); }}>
            <Icon name="plus" size={13} />
            <span>New task</span>
          </button>
        </div>
      </div>

      {#if taskId}
        <button
          type="button"
          class="btn subtle sm"
          onclick={() => { closeIfMobile(); navigate({ screen: 'chat', conversationId: projectId }); }}
        >
          <Icon name="chat" size={13} />
          <span>Switch to {projectId} main chat</span>
        </button>
      {/if}

      {#if openTasks.length === 0}
        <div class="insp-card">
          <span class="insp-card-sub">No open tasks in {projectId}.</span>
        </div>
      {:else}
        {#each openTasks as t (t.id)}
          <div class="insp-card">
            <div class="insp-card-head">
              <button
                type="button"
                class="insp-card-title truncate"
                onclick={() => { closeIfMobile(); navigate({ screen: 'chat', conversationId: t.conversationId ?? `${projectId}__${t.id}` }); }}
              >
                <span class="dot {t.status === 'waiting' ? 'waiting' : t.status === 'working' ? 'working' : 'idle'}"></span>
                {t.id}
              </button>
              <div class="head-actions">
                <button type="button" class="btn icon sm" title="Restart task" onclick={() => onRestartTask(t.id)}>
                  <Icon name="refresh" size={12} />
                </button>
                <button type="button" class="btn icon sm" title="Close task" onclick={() => onCloseTask(t.id)}>
                  <Icon name="check" size={12} />
                </button>
              </div>
            </div>
            <div class="insp-card-sub">{t.title}</div>
          </div>
        {/each}
      {/if}

      {#if members.length > 0}
        <div class="section-label"><span>Repositories</span><span class="nums">{members.length}</span></div>
        {#each members as m (m.name)}
          <div class="insp-card">
            <div class="insp-card-head">
              <span class="insp-card-title mono">{m.name}</span>
              <span class="pill mono" class:waiting={m.dirty}>{m.branch}{m.dirty ? ' dirty' : ''}</span>
            </div>
          </div>
        {/each}
      {/if}

      {#if closedTasks.length > 0}
        <button type="button" class="btn sm" onclick={() => { closedExpanded = !closedExpanded; }}>
          <Icon name={closedExpanded ? 'chevron-down' : 'chevron-right'} size={13} />
          <span>Closed tasks ({closedTasks.length})</span>
        </button>
        {#if closedExpanded}
          {#each closedTasks as t (t.id)}
            <button
              type="button"
              class="insp-card"
              onclick={() => { closeIfMobile(); navigate({ screen: 'chat', conversationId: t.conversationId ?? `${projectId}__${t.id}` }); }}
            >
              <span class="insp-card-title mono">{t.id}</span>
              <span class="insp-card-sub truncate">{t.title}</span>
            </button>
          {/each}
        {/if}
      {/if}

    {:else if $inspectorTab === 'notes'}
      {#if notes.length === 0}
        <div class="insp-card"><span class="insp-card-sub">No project notes found.</span></div>
      {:else}
        {#each notes as n (n.id)}
          <button type="button" class="insp-card" onclick={() => openNoteDoc(n.id, n.name ?? n.title)}>
            <div class="insp-card-head">
              <span class="insp-card-title mono truncate">{n.title}</span>
              <Icon name="file" size={13} />
            </div>
            <span class="insp-card-sub truncate">
              {loadingNoteId === n.id ? 'Opening' : n.markdown.split('\n').find((l) => l.trim() && !l.startsWith('#')) ?? 'Click to read'}
            </span>
          </button>
        {/each}
      {/if}

    {:else if $inspectorTab === 'diffs'}
      <div class="insp-card-head">
        <span class="insp-card-sub">Working tree changes</span>
        <button type="button" class="btn subtle sm" disabled={loadingDiffs} onclick={fetchDiffs}>
          <Icon name="refresh" size={12} />
          <span>{loadingDiffs ? 'Checking' : 'Refresh'}</span>
        </button>
      </div>
      {#if loadingDiffs && diffs.length === 0}
        <div class="insp-card"><span class="insp-card-sub">Reading diffs</span></div>
      {:else if diffs.length === 0}
        <div class="insp-card"><span class="insp-card-sub">All repositories and worktrees are clean.</span></div>
      {:else}
        {#each diffs as repo (repo.id)}
          <div class="section-label">
            <span class="mono">{repo.title}</span>
            <span class="mono nums">{repo.summary}</span>
          </div>
          {#each repo.files as f (f.path)}
            <div class="diff-file">
              <div class="diff-file-head">
                <span class="truncate">{f.path}</span>
                <span class="nums">+{f.added} -{f.removed}</span>
              </div>
              <div class="diff-lines">
                {#each f.lines as line, idx (idx)}
                  <div class="diff-line {line.kind}">
                    <span class="diff-num">{line.number}</span>
                    <span>{line.kind === 'add' ? '+' : line.kind === 'remove' ? '-' : ' '}{line.text}</span>
                  </div>
                {/each}
              </div>
            </div>
          {/each}
        {/each}
      {/if}

    {:else}
      {#if requests.length === 0}
        <div class="insp-card"><span class="insp-card-sub">No recent requests or folds.</span></div>
      {:else}
        {#each requests as req (req.id)}
          <div class="insp-card">
            <div class="insp-card-head">
              <span class="insp-card-title truncate">{req.title}</span>
              <span class="msg-time">{formatClock(req.at)}</span>
            </div>
            <span class="insp-card-sub">{req.summary}</span>
          </div>
        {/each}
      {/if}
    {/if}
  </div>
{/snippet}

<!-- Desktop side panel -->
<aside class="inspector desktop-only" aria-label="Project context">
  {@render inspectorBody()}
</aside>

<!-- Mobile bottom sheet -->
<div class="sheet-backdrop mobile-only" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) inspectorOpen.set(false); }}>
  <div class="sheet-panel" role="dialog" aria-label="{projectId} details">
    <div role="presentation" ontouchstart={onSheetTouchStart} ontouchend={onSheetTouchEnd}>
      <div class="sheet-handle"></div>
      <div class="modal-head">
      <h2>{projectId}</h2>
      <button type="button" class="btn icon sm" aria-label="Close" onclick={() => inspectorOpen.set(false)}>
        <Icon name="x" size={16} />
      </button>
      </div>
    </div>
    {@render inspectorBody()}
  </div>
</div>
