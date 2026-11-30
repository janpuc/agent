<script lang="ts">
  import { live } from './api';
  import Markdown from './Markdown.svelte';
  import { dayTimeLabel, href, openDialog, plainText } from './state';
  import type { ProjectDetail } from './types';
  let { project }: { project: ProjectDetail } = $props();
  const activeColumns = [
    {id:'working',title:'Working', status:'pass'},
    {id:'needs-you',title:'Needs you', status:'wait'},
    {id:'closing',title:'Closing', status:''}
  ] as const;
  let closedTasks = $derived(project.tasks.filter(task => task.column === 'closed'));
</script>

<div class="spread">
  <div><p class="eyebrow">{project.project.title} / Tasks</p><h2 id="board-title">Task board</h2></div>
  <span class="count">{project.openTasks} of {project.taskLimit} task slots used</span>
</div>
<div class="board">
  {#each activeColumns as column (column.id)}
    {@const tasks = project.tasks.filter(task => task.column === column.id)}
    <section class="lane">
      <header class="lane-head">
        <h3>{column.title}</h3>
        {#if column.status}<span class={'status ' + column.status} aria-hidden="true"></span>{:else}<span class="meta">{tasks.length}</span>{/if}
      </header>
      {#each tasks as task (task.id)}
        <div class="card">
          {#if task.conversationId}<a class="link" href={href('parallel', task.conversationId)}>{task.title}</a>{:else}<p class="label-strong">{task.title}</p>{/if}
          <p class="meta meta-pairs"><span class="mono">{task.id}</span><span>{task.summary}</span></p>
        </div>
      {:else}<p class="meta empty-lane">{column.id === 'closing' ? 'No tasks are closing.' : 'No tasks in this lane.'}</p>{/each}
    </section>
  {/each}
</div>
<div class="card surface">
  <h3>Notes</h3>
  {#each project.notes as note (note.id)}
    <details><summary>{note.title}</summary><div class="note-preview body-sm"><Markdown text={note.markdown}/></div></details>
  {:else}<p class="meta">No notes in this project.</p>{/each}
</div>
<div class="card surface">
  <h3>Requests and folds</h3>
  {#each project.requests as request (request.id)}
    <p class="meta spread">
      <span class="truncate" title={plainText(request.summary)}>{request.title}, {request.kind} {request.status}</span>
      <time datetime={request.at}>{dayTimeLabel(request.at, project.observedAt)}</time>
    </p>
  {:else}<p class="meta">No requests or folds.</p>{/each}
</div>
<details class="card surface closed-board">
  <summary class="closed-board-summary">Closed ({closedTasks.length})</summary>
  <div class="stack-xs mt-1">
    {#each closedTasks as task (task.id)}
      <div class="card">
        {#if task.conversationId}<a class="link" href={href('parallel', task.conversationId)}>{task.title}</a>{:else}<p class="label-strong">{task.title}</p>{/if}
        <p class="meta meta-pairs"><span class="mono">{task.id}</span><span>{task.summary}</span></p>
      </div>
    {:else}<p class="meta">No closed tasks.</p>{/each}
  </div>
</details>
{#if !$live}<div><button class="btn sm" type="button" onclick={() => openDialog('capture')}>Quick capture to Scratch</button></div>{/if}
