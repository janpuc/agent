<script lang="ts">
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import { answeredByRoom, hostUsage, isAttentionAnswered, rooms, sentByRoom, snapshot, sseConnected } from '../api';
  import { actionModal, navigate, paletteOpen, route, theme, toggleTheme } from '../state';
  import { formatRelative, splitConvId } from '../format';

  let quietOpen = $state(false);

  const attentionList = $derived($snapshot?.attention ?? []);
  const unreadAttention = $derived(
    attentionList.filter((a) => !isAttentionAnswered(a.conversationId, a.at, $answeredByRoom, $sentByRoom, $rooms))
  );
  const hasDecisions = $derived(unreadAttention.some((a) => a.kind !== 'ready'));

  const allProjects = $derived($snapshot?.projects ?? []);
  const activeProjects = $derived(
    allProjects.filter((p) => p.status === 'working' || p.status === 'waiting' || (p.openTasks ?? 0) > 0 || (p.needsCount ?? 0) > 0)
  );
  const quietProjects = $derived(
    allProjects.filter((p) => !activeProjects.includes(p))
  );

  const highestPool = $derived.by(() => {
    const pools = $hostUsage?.pools ?? $snapshot?.usage?.pools ?? [];
    if (!pools.length) return null;
    const fresh = pools.filter((p) => !p.stale);
    const list = fresh.length ? fresh : pools;
    return [...list].sort((a, b) => b.usedPercent - a.usedPercent)[0];
  });

  const activeConv = $derived($route.screen === 'chat' ? ($route.conversationId ?? '') : '');
  const activeProjId = $derived(activeConv ? splitConvId(activeConv).projectId : '');
</script>

<aside class="sidebar" aria-label="Workspace navigation">
  <div class="sidebar-top">
    <button type="button" class="brand" onclick={() => navigate({ screen: 'inbox' })}>
      <Mark size={22} />
      <span>Rex</span>
    </button>
    <div class="sidebar-top-actions">
      <button type="button" class="btn icon" title="Quick scratch" aria-label="Quick scratch" onclick={() => actionModal.set({ kind: 'scratch' })}>
        <Icon name="plus" size={16} />
      </button>
      <button type="button" class="btn icon" title="Command palette (⌘K)" aria-label="Command palette" onclick={() => paletteOpen.set(true)}>
        <Icon name="command" size={15} />
      </button>
    </div>
  </div>

  <nav class="sidebar-nav">
    <button type="button" class="nav-row" class:active={$route.screen === 'inbox'} onclick={() => navigate({ screen: 'inbox' })}>
      <Icon name="inbox" size={15} />
      <span>Inbox</span>
      <span class="spacer"></span>
      {#if unreadAttention.length > 0}
        <span class="badge-count" class:ready={!hasDecisions}>{unreadAttention.length}</span>
      {/if}
    </button>
    <button type="button" class="nav-row" class:active={$route.screen === 'pulse'} onclick={() => navigate({ screen: 'pulse' })}>
      <Icon name="pulse" size={15} />
      <span>Pulse</span>
    </button>
    <button type="button" class="nav-row" class:active={$route.screen === 'projects'} onclick={() => navigate({ screen: 'projects' })}>
      <Icon name="projects" size={15} />
      <span>Projects</span>
      <span class="spacer"></span>
      <span class="age nums">{allProjects.length}</span>
    </button>
    <button type="button" class="nav-row" class:active={$route.screen === 'search'} onclick={() => navigate({ screen: 'search' })}>
      <Icon name="search" size={15} />
      <span>Search</span>
    </button>
  </nav>

  <div class="sidebar-scroll">
    {#if activeProjects.length > 0}
      <div class="sidebar-section">
        <span>Active</span>
      </div>
      {#each activeProjects as p (p.id)}
        <button
          type="button"
          class="proj-row"
          class:active={activeConv === p.id}
          onclick={() => navigate({ screen: 'chat', conversationId: p.id })}
        >
          <span class="dot {p.status}"></span>
          <span class="truncate">{p.title}</span>
          {#if p.lastActivityAt}
            <span class="age">{formatRelative(p.lastActivityAt)}</span>
          {/if}
        </button>
        {#if p.tasks?.length}
          {#each p.tasks as t (t.id)}
            <button
              type="button"
              class="task-subrow"
              class:active={activeConv === t.conversationId}
              onclick={() => navigate({ screen: 'chat', conversationId: t.conversationId })}
              title={t.title}
            >
              <span class="dot {t.status === 'waiting' ? 'waiting' : t.status === 'working' ? 'working' : 'idle'}"></span>
              <span class="truncate">{t.id}</span>
            </button>
          {/each}
        {/if}
      {/each}
    {/if}

    <div class="sidebar-section">
      <button type="button" onclick={() => { quietOpen = !quietOpen; }}>
        <Icon name={quietOpen ? 'chevron-down' : 'chevron-right'} size={13} />
        <span>Quiet ({quietProjects.length})</span>
      </button>
    </div>
    {#if quietOpen || activeProjects.length === 0 || quietProjects.some((p) => p.id === activeProjId)}
      {#each quietProjects as p (p.id)}
        <button
          type="button"
          class="proj-row"
          class:active={activeConv === p.id}
          onclick={() => navigate({ screen: 'chat', conversationId: p.id })}
        >
          <span class="dot {p.status}"></span>
          <span class="truncate">{p.title}</span>
          {#if p.lastActivityAt}
            <span class="age">{formatRelative(p.lastActivityAt)}</span>
          {/if}
        </button>
      {/each}
    {/if}
  </div>

  <div class="sidebar-foot">
    <button type="button" class="host-pill" onclick={() => navigate({ screen: 'pulse' })} title="System pulse and usage">
      <span class="dot" class:working={$sseConnected} class:waiting={!$sseConnected}></span>
      {#if highestPool}
        <span class="truncate nums">{highestPool.name} {highestPool.usedPercent}%</span>
      {:else}
        <span class="truncate">aether</span>
      {/if}
    </button>
    <button type="button" class="btn icon" title="Switch theme" aria-label="Switch theme" onclick={toggleTheme}>
      <Icon name={$theme === 'dark' ? 'sun' : 'moon'} size={15} />
    </button>
  </div>
</aside>
