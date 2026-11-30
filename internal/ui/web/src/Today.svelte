<script lang="ts">
  import { live } from './api';
  import { attentionClass, countLabel, dayLabel, dayTimeLabel, go, href, openDialog, openSource, timeLabel } from './state';
  import type { Snapshot, TimelineItem } from './types';
  import { needsCount } from './attention';
  let { snapshot, framed = false }: { snapshot: Snapshot; framed?: boolean } = $props();
  let data = $derived(snapshot.today);
  let reviewed = $state(false);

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
  <p class="eyebrow">{dayLabel(snapshot.observedAt)}</p>
  <p class="muted body-sm mb-2">Schedules across all projects.</p>
  {@render panels()}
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
