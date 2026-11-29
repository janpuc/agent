<script lang="ts">
  import Icon from './Icon.svelte';
  import { live } from './api';
  import { attentionClass, countLabel, dayLabel, dayTimeLabel, go, href, openDialog, openSource, timeLabel } from './state';
  import type { Snapshot, TimelineItem } from './types';
  import { needsCount } from './attention';
  let { snapshot }: { snapshot: Snapshot } = $props();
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

<main class="page-today" class:today-with-nav={$live}>
  <div class="today">
    <header class="today-hero">
      <div class="today-hero-copy">
        <p class="eyebrow mono">{dayLabel(snapshot.observedAt)}, {snapshot.timeZone}</p>
        <h1>Today</h1>
        <p class="muted">Catch up on what changed, then see what’s next.</p>
      </div>
      <div class="row">
        <a class="btn primary" href={href('needs')}>Needs you <span class="count">{needsCount(snapshot.attention)}</span></a>
        {#if $live}
          <a class="btn" href={href('projects')}>Projects</a>
        {:else}
          <button type="button" class="btn" onclick={() => openDialog('capture')}>Quick capture</button>
        {/if}
      </div>
    </header>
    <div class="today-grid">
      <section class="today-panel" aria-labelledby="changes-title">
        <div class="spread"><h2 id="changes-title">Since you last looked</h2><span class="count">{countLabel(data.changes.length, 'change')}</span></div>
        <p class="meta spread"><span>Review baseline: {dayTimeLabel(reviewed ? snapshot.observedAt : data.baselineAt, snapshot.observedAt)}</span><span>All projects</span></p>
        {#each data.changes as item (item.id)}{@render timeline(item)}{:else}<p class="meta">No changes reported since this baseline.</p>{/each}
        <div class="rule">
          <button type="button" class="btn sm" onclick={() => reviewed = true}>Mark reviewed</button>
          {#if reviewed}<p class="receipt mt-2" role="status">{$live ? 'Baseline moved on this device.' : 'Fixture baseline updated.'} Open decisions stay in Needs you.</p>{/if}
        </div>
      </section>
      <section class="today-panel" aria-labelledby="upcoming-title">
        <div class="spread"><h2 id="upcoming-title">Upcoming</h2><span class="meta mono">Warsaw time</span></div>
        {#each data.upcoming as item (item.id)}{@render timeline(item, false)}{:else}<p class="meta">No upcoming items reported.</p>{/each}
        <p class="meta rule">{$live ? 'Schedules' : 'Example schedule'} as of {timeLabel(snapshot.observedAt)}</p>
      </section>
      <section class="today-panel" aria-labelledby="completed-title">
        <div class="spread"><h2 id="completed-title">Completed runs</h2>
          {#if data.completed[0]?.label}<span class="status pass">{data.completed[0].label}</span>{/if}
        </div>
        {#each data.completed as item (item.id)}{@render timeline(item, false)}{:else}<p class="meta">No completed runs reported.</p>{/each}
      </section>
      <aside class="today-panel" aria-label="Observation coverage">
        <h2>Coverage</h2>
        <p class="muted body-sm">{data.coverage}</p>
        <p class="meta rule">No messages, reminders or schedules are created by this {$live ? 'page' : 'preview'}.</p>
      </aside>
    </div>
  </div>
  {#if $live}
    <nav class="phone-nav today-bottom-nav" aria-label="Phone navigation">
      {#each [{id:'needs', title:'Needs you'}, {id:'today', title:'Today'}, {id:'projects', title:'Projects'}] as const as item (item.id)}
        <a class="navitem" href={href(item.id)} aria-current={item.id === 'today' ? 'page' : undefined}>
          <Icon name={item.id}/><span>{item.title}</span>
        </a>
      {/each}
    </nav>
  {/if}
</main>
