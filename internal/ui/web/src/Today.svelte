<script lang="ts">
  import { onMount } from 'svelte';
  import { answeredByRoom, hostUsage, isAttentionAnswered, live, refreshUsage, rooms, sentByRoom } from './api';
  import { ageLabel, attentionClass, countLabel, dayLabel, dayTimeLabel, go, href, openDialog, openSource, percentLabel, statusClass, statusLabel, timeLabel, wide, windowLabel } from './state';
  import type { Pool, Snapshot, TimelineItem } from './types';
  import { needsCount } from './attention';
  let { snapshot, framed = false }: { snapshot: Snapshot; framed?: boolean } = $props();
  let data = $derived(snapshot.today);
  let reviewed = $state(false);
  onMount(() => { if ($live && $hostUsage === undefined) void refreshUsage(); });

  let workingCount = $derived(snapshot.projects.filter(p => p.status === 'working').length);
  let waitingCount = $derived(needsCount(snapshot.attention.filter(item =>
    !(item.kind !== 'ready' && isAttentionAnswered(item.conversationId, item.at, $answeredByRoom, $sentByRoom, $rooms))
  )));
  let activeProjects = $derived([...snapshot.projects]
    .filter(p => p.status !== 'stopped')
    .sort((a, b) => (b.lastActivityAt ?? '').localeCompare(a.lastActivityAt ?? '') || a.title.localeCompare(b.title)));

  let usageHighlight = $derived.by(() => {
    const src = $hostUsage;
    if (!src || !src.pools.length) return undefined;
    const readAt = src.observedAt || snapshot.observedAt;
    const nonStale = src.pools.filter(p => !p.stale);
    const hottest = nonStale.reduce<Pool | undefined>((best, p) => !best || p.usedPercent > best.usedPercent ? p : best, undefined);
    if (hottest && hottest.usedPercent >= 85) {
      return { cls: 'block', text: `${hottest.name}: ${windowLabel(hottest.window)} is at ${percentLabel(hottest.usedPercent)} used` };
    }
    const stale = src.pools.find(p => p.stale);
    if (stale) {
      return { cls: 'wait', text: `${stale.name}: stale, last read ${ageLabel(stale.observedAt ?? '', readAt)}` };
    }
    const top = hottest ?? src.pools[0];
    return {
      cls: top.usedPercent >= 70 ? 'wait' : 'pass',
      text: `${top.name}: ${windowLabel(top.window)} is at ${percentLabel(top.usedPercent)} used`,
    };
  });

  function openItem(item: TimelineItem) {
    const source = snapshot.attention.find(source => source.id === item.sourceId);
    if (source) openSource(source);
    else if (item.id === 'fold') go('board');
  }
</script>

{#snippet timeline(item: TimelineItem, badge = true)}
  <article class="timeline">
    <time datetime={item.at}>{timeLabel(item.at)}</time>
    <div class="timeline-item">
      <div class="spread">
        <h3>
          {#if item.sourceId || item.id === 'fold'}
            <button class="link" type="button" onclick={() => openItem(item)}>{item.title}</button>
          {:else}{item.title}{/if}
        </h3>
        {#if badge && item.kind}<span class={'status ' + attentionClass[item.kind]}>{item.label}</span>{/if}
      </div>
      <p class="meta">{item.subtitle}</p>
    </div>
  </article>
{/snippet}

{#snippet panels()}
  {#if framed && !data.upcoming.length && !data.completed.length}
    <p class="meta">Nothing scheduled.</p>
  {:else}
  <div class="today-grid" class:today-framed={framed}>
    {#if !framed}<section class="today-panel" aria-labelledby="changes-title">
      <div class="spread"><h2 id="changes-title">Since you last looked</h2><span class="count">{countLabel(data.changes.length, 'change')}</span></div>
      <p class="meta spread"><span>Review baseline: {dayTimeLabel(reviewed ? snapshot.observedAt : data.baselineAt, snapshot.observedAt)}</span><span>All projects</span></p>
      {#each data.changes as item (item.id)}{@render timeline(item)}{:else}<p class="meta">No changes reported since this baseline.</p>{/each}
      <div class="rule">
        <button type="button" class="btn sm" onclick={() => reviewed = true}>Mark reviewed</button>
        {#if reviewed}<p class="receipt mt-2" role="status">Fixture baseline updated. Open decisions stay in Needs you.</p>{/if}
      </div>
    </section>{/if}
    {#if !framed || data.upcoming.length}
    <section class="today-panel" aria-labelledby="upcoming-title">
      <h2 id="upcoming-title">Upcoming</h2>
      {#each data.upcoming as item (item.id)}{@render timeline(item, false)}{:else}<p class="meta">Nothing scheduled.</p>{/each}
      <p class="meta rule">{$live ? 'Schedules' : 'Example schedule'} as of {timeLabel(snapshot.observedAt)}</p>
    </section>
    {/if}
    {#if !framed || data.completed.length}
    <section class="today-panel" aria-labelledby="completed-title">
      <div class="spread"><h2 id="completed-title">Completed runs</h2>
        {#if data.completed[0]?.label}<span class="status pass">{data.completed[0].label}</span>{/if}
      </div>
      {#each data.completed as item (item.id)}{@render timeline(item, false)}{:else}<p class="meta">No completed runs.</p>{/each}
    </section>
    {/if}
    {#if !framed}<aside class="today-panel" aria-label="Observation coverage">
      <h2>Coverage</h2>
      <p class="muted body-sm">{data.coverage}</p>
      <p class="meta rule">No messages, reminders or schedules are created by this preview.</p>
    </aside>{/if}
  </div>
  {/if}
{/snippet}

<!-- Live Today sits in the phone frame, which owns its title and bottom bar. The fixture page keeps
     the change review and coverage panels. -->
{#if framed}
  <div class="today-live-stack">
    <p class="eyebrow">{dayLabel(snapshot.observedAt)}</p>
    {#if $live}
      <section class="card surface today-alive" aria-labelledby="alive-title">
        <div class="spread">
          <h2 id="alive-title" class="h3">System alive</h2>
          <span class="status pass">Updated at {timeLabel(snapshot.observedAt)}</span>
        </div>
        <p class="body-sm num">{workingCount} working, {waitingCount} waiting for you</p>
        {#if usageHighlight}
          <div class="spread today-usage-row">
            <span class={'status ' + usageHighlight.cls}>{usageHighlight.text}</span>
            <a class="btn quiet sm xs" href={href('usage')}>Usage</a>
          </div>
        {:else if $hostUsage === null}
          <div class="spread today-usage-row">
            <span class="meta">No subscription usage reported yet.</span>
            <a class="btn quiet sm xs" href={href('usage')}>Usage</a>
          </div>
        {/if}
      </section>
      {#if activeProjects.length}
        <section class="card surface today-activity" aria-labelledby="activity-title">
          <h2 id="activity-title" class="h3">Latest project activity</h2>
          <div class="today-activity-list">
            {#each activeProjects as p (p.id)}
              <a class="today-activity-row" href={href($wide ? 'board' : 'chat', p.conversationId ?? p.id)}>
                <span class="today-activity-name">
                  <span class="label-strong">{p.title}</span>
                  <span class={'status ' + statusClass[p.status]}>{statusLabel[p.status]}</span>
                </span>
                <time class="meta num" datetime={p.lastActivityAt}>{p.lastActivityAt ? dayTimeLabel(p.lastActivityAt, snapshot.observedAt) : 'No recent chat'}</time>
              </a>
            {/each}
          </div>
        </section>
      {/if}
    {:else}
      <p class="muted body-sm mb-2">Schedules across all projects.</p>
    {/if}
    {@render panels()}
  </div>
{:else}
<main class="page-today">
  <div class="today">
    <header class="today-hero">
      <div class="today-hero-copy">
        <p class="eyebrow">{dayLabel(snapshot.observedAt)}</p>
        <h1>Today</h1>
        <p class="muted">Catch up on what changed, then see what’s next.</p>
      </div>
      <div class="row">
        <a class="btn primary" href={href('needs')}>Needs you <span class="count">{needsCount(snapshot.attention)}</span></a>
        <button type="button" class="btn" onclick={() => openDialog('capture')}>Quick capture</button>
      </div>
    </header>
    {@render panels()}
  </div>
</main>
{/if}
