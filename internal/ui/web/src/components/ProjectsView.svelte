<script lang="ts">
  import Icon from './Icon.svelte';
  import { snapshot } from '../api';
  import { actionModal, navigate, theme, toggleTheme } from '../state';
  import { formatRelative, livePhaseLabel, shortModel } from '../format';

  let filter = $state('');

  const all = $derived($snapshot?.projects ?? []);
  const filtered = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return all;
    return all.filter((p) =>
      p.title.toLowerCase().includes(q) ||
      (p.model ?? '').toLowerCase().includes(q) ||
      (p.tasks ?? []).some((t) => t.id.toLowerCase().includes(q) || t.title.toLowerCase().includes(q))
    );
  });

  const activeList = $derived(
    filtered.filter((p) => p.status === 'working' || p.status === 'waiting' || (p.openTasks ?? 0) > 0)
  );
  const quietList = $derived(
    filtered.filter((p) => !activeList.includes(p))
  );
</script>

<header class="stage-head">
  <div class="head-left">
    <div class="head-title-wrap">
      <div class="head-title">Projects</div>
    </div>
  </div>
  <div class="head-actions">
    <button type="button" class="btn primary sm" onclick={() => actionModal.set({ kind: 'scratch' })}>
      <Icon name="plus" size={14} />
      <span>Scratch</span>
    </button>
    <button type="button" class="btn icon mobile-only" aria-label="Switch theme" onclick={toggleTheme}>
      <Icon name={$theme === 'dark' ? 'sun' : 'moon'} size={16} />
    </button>
  </div>
</header>

<div class="page-scroll">
  <div class="page-inner">
    <div class="search-bar-wrap">
      <span class="icon-lead"><Icon name="search" size={15} /></span>
      <input class="search-bar" type="search" placeholder="Filter projects, tasks or models" bind:value={filter} />
    </div>

    {#if activeList.length > 0}
      <section>
        <div class="section-label">
          <span>Active projects</span>
          <span class="nums">{activeList.length}</span>
        </div>
        <div class="surface-list">
          {#each activeList as p (p.id)}
            <div class="project-row">
              <button type="button" class="project-row-main" onclick={() => navigate({ screen: 'chat', conversationId: p.id })}>
                <div class="project-row-left">
                  <span class="dot {p.status}"></span>
                  <div class="head-title-wrap">
                    <span class="project-name">{p.title}</span>
                    <span class="project-meta">
                      {#if p.live?.state === 'working'}
                        {livePhaseLabel(p.live.phase, p.live.activeTools)}
                      {:else}
                        {p.summary}
                      {/if}
                    </span>
                  </div>
                </div>
                <div class="head-actions">
                  {#if p.model}
                    <span class="pill mono desktop-only">{shortModel(p.model)}</span>
                  {/if}
                  {#if p.lastActivityAt}
                    <span class="msg-time">{formatRelative(p.lastActivityAt)}</span>
                  {/if}
                </div>
              </button>
              {#if p.tasks?.length}
                <div class="task-chips">
                  {#each p.tasks as t (t.id)}
                    <button
                      type="button"
                      class="task-chip"
                      onclick={() => navigate({ screen: 'chat', conversationId: t.conversationId })}
                    >
                      <span class="dot {t.status === 'waiting' ? 'waiting' : t.status === 'working' ? 'working' : 'idle'}"></span>
                      <span class="mono">{t.id}</span>
                    </button>
                  {/each}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      </section>
    {/if}

    {#if quietList.length > 0}
      <section>
        <div class="section-label">
          <span>All other projects</span>
          <span class="nums">{quietList.length}</span>
        </div>
        <div class="surface-list">
          {#each quietList as p (p.id)}
            <button type="button" class="list-row clickable" onclick={() => navigate({ screen: 'chat', conversationId: p.id })}>
              <div class="project-row-left">
                <span class="dot {p.status}"></span>
                <div class="head-title-wrap">
                  <span class="project-name">{p.title}</span>
                  <span class="project-meta">{p.summary}</span>
                </div>
              </div>
              <div class="head-actions">
                {#if p.model}
                  <span class="pill mono desktop-only">{shortModel(p.model)}</span>
                {/if}
                {#if p.lastActivityAt}
                  <span class="msg-time">{formatRelative(p.lastActivityAt)}</span>
                {/if}
              </div>
            </button>
          {/each}
        </div>
      </section>
    {/if}
  </div>
</div>
