<script lang="ts">
  import { live } from './api';
  import { countLabel, go, href, openDialog, statusClass, statusLabel } from './state';
  import type { Snapshot } from './types';

  // The project list, shared by the phone shell and the wide page, where it becomes a grid.
  let { snapshot, grid = false }: { snapshot: Snapshot; grid?: boolean } = $props();
</script>

<p class="meta spread"><span>{$live ? 'All projects' : 'Synthetic workspace'}</span><span>{countLabel(snapshot.projects.length, 'project')}</span></p>
<div class={grid ? 'project-grid' : 'stack'}>
  {#each snapshot.projects as project (project.id)}
    {#if project.id === 'scratch' && !$live}
      <article class="card">
        <div class="spread"><h3>{project.title}</h3><span class="meta">{statusLabel[project.status]}</span></div>
        <p class="meta">{project.summary}</p>
        <div class="row mt-1">
          <button class="btn sm" type="button" onclick={() => openDialog('capture')}>New scratch</button>
          {#if project.conversationId}<a class="btn quiet sm" href={href('chat', project.conversationId)}>Open conversation</a>{/if}
        </div>
      </article>
    {:else}
      <button class="attention" class:blocker={project.status === 'blocked'} type="button" onclick={() => project.status === 'blocked' && !$live ? openDialog('blocker') : go('chat', project.conversationId)}>
        <span class="spread"><span class="headline">{project.title}</span><span class={'status ' + statusClass[project.status]}>{statusLabel[project.status]}</span></span>
        <span class="meta">{project.summary}</span>
      </button>
    {/if}
  {:else}<p class="meta">No projects are in this workspace.</p>{/each}
</div>
