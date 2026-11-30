<script lang="ts">
  import { onMount } from 'svelte';
  import { focus, hostUsage, live, projects, refreshUsage } from './api';
  import { ageLabel, dayTimeLabel, percentLabel, timeLabel, untilLabel, windowLabel } from './state';
  import type { Pool, Snapshot } from './types';

  // Usage of each AI subscription, as a page. Every number says what it is, how fresh it is and,
  // when it is high or stale, the one thing to do about it.
  let { snapshot, wide = false }: { snapshot: Snapshot; wide?: boolean } = $props();
  onMount(() => { if ($live) void refreshUsage(); });

  let source = $derived($live ? $hostUsage : $projects[$focus.project]?.usage);
  let readAt = $derived(source?.observedAt || snapshot.observedAt);
  type Level = 'ok' | 'warn' | 'high';
  // Under 70% leaves room, from 85% the agents should move new work elsewhere, as the model
  // allocation rule says.
  const level = (used: number): Level => used >= 85 ? 'high' : used >= 70 ? 'warn' : 'ok';
  const levelLabel: Record<Level, string> = { ok: 'Has room', warn: 'Getting full', high: 'Nearly used up' };
  const levelClass: Record<Level, string> = { ok: 'pass', warn: 'wait', high: 'block' };
  const windowOrder: Record<string, number> = { '5h': 0, day: 1, week: 2, month: 3 };
  const windowRank = (key: string) => windowOrder[key.split(':')[0]] ?? 99;
  let subscriptions = $derived(Object.entries((source?.pools ?? []).reduce<Record<string, Pool[]>>((all, pool) =>
    ({ ...all, [pool.name]: [...(all[pool.name] ?? []), pool] }), {}))
    .map(([name, pools]) => {
      const sorted = [...pools].sort((a, b) => windowRank(a.window) - windowRank(b.window) || a.window.localeCompare(b.window));
      const stale = sorted.find(pool => pool.stale);
      const fullest = sorted.reduce((a, b) => b.usedPercent > a.usedPercent ? b : a);
      return { name, pools: sorted, stale, fullest, level: level(fullest.usedPercent) };
    }));
  let alerts = $derived(subscriptions.filter(sub => sub.stale || sub.level === 'high'));

  function resetLabel(pool: Pool) {
    if (!pool.resetsAt) return 'No reset time reported';
    if (new Date(pool.resetsAt).getTime() <= new Date(readAt).getTime()) return 'Reset time has passed, waiting for a fresh reading';
    const soon = new Date(pool.resetsAt).getTime() - new Date(readAt).getTime() < 864e5;
    return soon ? `Resets in ${untilLabel(pool.resetsAt, readAt)}, at ${timeLabel(pool.resetsAt)}` : `Resets ${dayTimeLabel(pool.resetsAt, readAt)}`;
  }
  function nextStep(sub: typeof subscriptions[number]) {
    if (sub.stale) return `Last read ${ageLabel(sub.stale.observedAt ?? '', readAt)}, so the real numbers may be higher. Check the provider login on this host to refresh it.`;
    const pool = sub.fullest;
    const until = pool.resetsAt ? ' until it resets ' + dayTimeLabel(pool.resetsAt, readAt) : '';
    return `${windowLabel(pool.window)} is at ${percentLabel(pool.usedPercent)}. Give new work to another subscription${until}.`;
  }
</script>

<div class="usage-page" class:usage-wide={wide}>
  <p class="muted body-sm">How much of each AI subscription the agents have used in its current window. A window starts again at 0% when it resets.</p>
  {#if source}
    <p class="meta">Updated at {timeLabel(readAt)}.</p>
    <ul class="usage-legend meta" aria-label="Levels">
      <li><span class="status pass">Has room</span> under 70%</li>
      <li><span class="status wait">Getting full</span> 70 to 84%</li>
      <li><span class="status block">Nearly used up</span> 85% and more</li>
    </ul>
    {#if alerts.length}
      <section class="card usage-alerts" aria-labelledby="usage-alerts-title">
        <h2 id="usage-alerts-title" class="h3">{alerts.length === 1 ? 'One thing to do' : 'Things to do'}</h2>
        <ul class="stack-xs">
          {#each alerts as sub (sub.name)}<li class="body-sm"><strong>{sub.name}</strong>: {nextStep(sub)}</li>{/each}
        </ul>
      </section>
    {/if}
    <div class="usage-grid">
      {#each subscriptions as sub (sub.name)}
        <section class="card usage-card" aria-labelledby={'usage-' + sub.name}>
          <div class="spread">
            <h2 class="h3" id={'usage-' + sub.name}>{sub.name}</h2>
            {#if sub.stale}<span class="status wait">Stale</span>{:else}<span class={'status ' + levelClass[sub.level]}>{levelLabel[sub.level]}</span>{/if}
          </div>
          {#each sub.pools as pool (pool.window)}
            <div class="usage-window">
              <p class="spread"><span class="body-sm">{windowLabel(pool.window)}</span><span class="body-sm num">{percentLabel(pool.usedPercent)} used</span></p>
              <progress class={'usage-meter ' + (pool.stale || sub.stale ? 'stale' : level(pool.usedPercent))} value={pool.usedPercent} max="100" aria-label={sub.name + ', ' + windowLabel(pool.window) + ', ' + percentLabel(pool.usedPercent) + ' used'}></progress>
              <p class="meta">{resetLabel(pool)}</p>
            </div>
          {/each}
          {#if sub.stale}<p class="meta usage-step">Last read {ageLabel(sub.stale.observedAt ?? '', readAt)}. The numbers may be out of date.</p>{/if}
        </section>
      {:else}<p class="meta">No subscription usage was reported on this host.</p>{/each}
    </div>
  {:else if source === null}
    <p class="meta" role="status">No subscription usage reported yet.</p>
  {:else}
    <p class="meta" role="status">Loading usage</p>
  {/if}
</div>
