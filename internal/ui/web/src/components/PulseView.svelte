<script lang="ts">
  import Icon from './Icon.svelte';
  import { hostUsage, loadSnapshot, loadUsage, snapshot, sseConnected } from '../api';
  import { navigate, theme, toggleTheme } from '../state';
  import { formatClock, formatElapsed, formatRelative, formatReset, livePhaseLabel, shortModel } from '../format';
  import type { Pool } from '../types';

  let tick = $state(Date.now());
  let refreshing = $state(false);

  $effect(() => {
    void loadUsage();
    const id = setInterval(() => { tick = Date.now(); }, 1000);
    return () => clearInterval(id);
  });

  const projects = $derived($snapshot?.projects ?? []);
  const openTasksTotal = $derived(projects.reduce((sum, p) => sum + (p.openTasks ?? 0), 0));
  const workingCount = $derived(
    projects.filter((p) => p.status === 'working' || p.live?.state === 'working').length +
    projects.reduce((sum, p) => sum + (p.tasks ?? []).filter((t) => t.status === 'working' || t.live?.state === 'working').length, 0)
  );
  const waitingCount = $derived($snapshot?.attention?.length ?? 0);

  const groupedPools = $derived.by(() => {
    const raw = $hostUsage?.pools ?? $snapshot?.usage?.pools ?? [];
    const byName = new Map<string, Pool[]>();
    for (const p of raw) {
      const arr = byName.get(p.name) ?? [];
      arr.push(p);
      byName.set(p.name, arr);
    }
    return [...byName.entries()].map(([name, windows]) => {
      const stale = windows.every((w) => w.stale);
      const maxPct = Math.max(...windows.map((w) => w.usedPercent));
      const tone = stale ? 'stale' : maxPct >= 85 ? 'high' : maxPct >= 70 ? 'warn' : 'ok';
      return { name, windows, stale, maxPct, tone };
    });
  });

  const recentProjects = $derived(
    [...projects]
      .filter((p) => p.lastActivityAt)
      .sort((a, b) => (b.lastActivityAt ?? '').localeCompare(a.lastActivityAt ?? ''))
      .slice(0, 8)
  );

  const upcoming = $derived($snapshot?.today?.upcoming ?? []);

  async function refresh() {
    refreshing = true;
    await Promise.all([loadSnapshot(), loadUsage()]);
    refreshing = false;
  }
</script>

<header class="stage-head">
  <div class="head-left">
    <div class="head-title-wrap">
      <div class="head-title">Pulse</div>
    </div>
  </div>
  <div class="head-actions">
    <span class="pill" class:working={$sseConnected} class:waiting={!$sseConnected}>
      <span class="dot" class:working={$sseConnected} class:waiting={!$sseConnected}></span>
      {$sseConnected ? 'Live' : 'Reconnecting'}
    </span>
    <button type="button" class="btn icon" title="Refresh" aria-label="Refresh" disabled={refreshing} onclick={refresh}>
      <Icon name="refresh" size={15} />
    </button>
    <button type="button" class="btn icon mobile-only" aria-label="Switch theme" onclick={toggleTheme}>
      <Icon name={$theme === 'dark' ? 'sun' : 'moon'} size={16} />
    </button>
  </div>
</header>

<div class="page-scroll">
  <div class="page-inner">
    <div class="kpi-strip">
      <div class="kpi-box">
        <span class="kpi-label">Working now</span>
        <span class="kpi-val"><span class="dot" class:working={workingCount > 0} class:idle={workingCount === 0}></span>{workingCount}</span>
      </div>
      <div class="kpi-box">
        <span class="kpi-label">Needs you</span>
        <span class="kpi-val"><span class="dot" class:waiting={waitingCount > 0} class:idle={waitingCount === 0}></span>{waitingCount}</span>
      </div>
      <div class="kpi-box">
        <span class="kpi-label">Open tasks</span>
        <span class="kpi-val">{openTasksTotal}</span>
      </div>
      <div class="kpi-box">
        <span class="kpi-label">Last update</span>
        <span class="kpi-val mono">{formatClock($snapshot?.observedAt) || 'Now'}</span>
      </div>
    </div>

    {#if groupedPools.length > 0}
      <section>
        <div class="section-label">
          <span>AI Subscriptions</span>
          {#if $hostUsage?.observedAt}
            <span class="mono nums">Updated {formatClock($hostUsage.observedAt)}</span>
          {/if}
        </div>
        <div class="usage-grid">
          {#each groupedPools as g (g.name)}
            <div class="usage-card">
              <div class="usage-head">
                <span class="usage-name">{g.name}</span>
                {#if g.stale}
                  <span class="pill">Stale</span>
                {:else if g.tone === 'high'}
                  <span class="pill danger">{g.maxPct}%</span>
                {:else if g.tone === 'warn'}
                  <span class="pill waiting">{g.maxPct}%</span>
                {:else}
                  <span class="pill working">{g.maxPct}%</span>
                {/if}
              </div>
              {#each g.windows as w (w.window)}
                <div class="usage-win">
                  <div class="usage-win-top">
                    <span>{w.window}</span>
                    <span class="mono nums">{w.usedPercent}%</span>
                  </div>
                  <progress
                    class="meter"
                    class:stale={w.stale}
                    class:high={!w.stale && w.usedPercent >= 85}
                    class:warn={!w.stale && w.usedPercent >= 70 && w.usedPercent < 85}
                    value={w.usedPercent}
                    max="100"
                  ></progress>
                  <span class="usage-win-reset">{formatReset(w.resetsAt, tick)}</span>
                </div>
              {/each}
            </div>
          {/each}
        </div>
      </section>
    {/if}

    <div class="two-col">
      <section>
        <div class="section-label">
          <span>Recent activity</span>
          <span class="nums">{recentProjects.length}</span>
        </div>
        <div class="surface-list">
          {#each recentProjects as p (p.id)}
            <button type="button" class="list-row clickable" onclick={() => navigate({ screen: 'chat', conversationId: p.id })}>
              <div class="project-row-left">
                <span class="dot {p.status}"></span>
                <div class="head-title-wrap">
                  <span class="project-name">{p.title}</span>
                  <span class="project-meta">
                    {#if p.live?.state === 'working'}
                      {livePhaseLabel(p.live.phase, p.live.activeTools)} {formatElapsed(p.live.startedAt, tick)}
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
                <span class="msg-time">{formatRelative(p.lastActivityAt, tick)}</span>
              </div>
            </button>
          {/each}
        </div>
      </section>

      <section>
        <div class="section-label">
          <span>Scheduled runs</span>
          <span class="nums">{upcoming.length}</span>
        </div>
        {#if upcoming.length > 0}
          <div class="surface-list">
            {#each upcoming as item (item.id)}
              <div class="list-row">
                <div class="head-title-wrap">
                  <span class="project-name">{item.title}</span>
                  <span class="project-meta">{item.subtitle}</span>
                </div>
                <span class="pill mono nums">{formatClock(item.at)}</span>
              </div>
            {/each}
          </div>
        {:else}
          <div class="empty-card">
            <Icon name="clock" size={20} />
            <h3>No scheduled runs</h3>
            <p>Upcoming cron and one-shot schedules across all projects appear here.</p>
          </div>
        {/if}
      </section>
    </div>
  </div>
</div>
