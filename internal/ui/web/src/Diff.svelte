<script lang="ts">
  import Icon from './Icon.svelte';
  import { countLabel, timeLabel } from './state';
  import type { Diff } from './types';
  let { diff }: { diff: Diff } = $props();
</script>

<div class="stack-xs">
  <div class="spread">
    <div class="inline-pair"><h2 id="diff-title" tabindex="-1">{diff.title}</h2><span class="meta mono meta-pairs"><span>Turn {diff.turn}</span><span>{diff.revision}</span></span></div>
    <span class="status pass">{diff.passed} passed</span>
  </div>
  <p class="meta meta-pairs"><span>Captured {timeLabel(diff.at)}</span><span>{countLabel(diff.suites, 'suite')}</span><span>{diff.coverage}</span></p>
</div>

{#each diff.files as file, index (file.path)}
  <details class="diff-card" open={index === 0}>
    <summary>
      <span class="diff-file"><span class="tool-chevron"><Icon name="chevron"/></span>{file.path}</span>
      <span class="diff-stats">{#if file.added}<span class="plus">+{file.added}</span>{/if}{#if file.removed}<span class="minus">−{file.removed}</span>{/if}</span>
    </summary>
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (Scrollable diff must be keyboard reachable.) -->
    <pre class="diff" tabindex="0" aria-label={'Diff for ' + file.path}>{#each file.lines as line}<span class="dl" class:add={line.kind === 'add'} class:del={line.kind === 'remove'}><span class="ln" aria-hidden="true" data-gutter={line.number}></span><span class="sig" aria-hidden="true" data-gutter={line.kind === 'add' ? '+' : line.kind === 'remove' ? '−' : ''}></span><span>{line.text}</span></span>{/each}</pre>
  </details>
{:else}<p class="meta">No files changed in this diff.</p>{/each}

<div class="card surface">
  <div class="spread"><span class="label-strong">{diff.repo.title}</span><span class="meta mono meta-pairs"><span>{diff.repo.branch}</span><span>{diff.repo.ahead}&nbsp;ahead</span></span></div>
  <p class="meta">{diff.repo.summary}</p>
</div>
<p class="meta rule">Pinned to the originating turn, not the current workspace.</p>
