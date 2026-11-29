<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Message from './Message.svelte';
  import Composer from './Composer.svelte';
  import Today from './Today.svelte';
  import ConversationStatus from './ConversationStatus.svelte';
  import { focus, live, projects, refreshProject, rooms, refreshRoom } from './api';
  import type { ConversationSource } from './api';
  import { attentionClass, countLabel, dayLabel, focusPhoneDraft, go, href, openDialog, openSource, returnAttention, statusClass, statusLabel, timeLabel, zoneLabel } from './state';
  import { triageLabel } from './attention';
  import type { Route } from './state';
  import type { Snapshot } from './types';

  let { snapshot, route, source, retrySource }: { snapshot: Snapshot; route: Route; source: ConversationSource; retrySource: () => void } = $props();
  let id = $derived(route.conversationId ?? $focus.task);
  let room = $derived($rooms[id]);
  let roomMessages = $derived(room?.items.filter(m => !m.surface) ?? []);
  const groups = [{kind:'blocker', title:'Blocked'}, {kind:'decision', title:'Decisions'}, {kind:'ready', title:'Replies to read'}] as const;
  let triage = $derived(triageLabel(snapshot.attention));
  let chatScroller = $state<HTMLDivElement>();
  let earlier = $state<Record<string, 'loading' | 'failed'>>({});
  let lastScrolled = $state('');

  async function loadEarlier() {
    const scroller = chatScroller;
    const roomId = id;
    if (!scroller || !room?.before || earlier[roomId] === 'loading') return;
    earlier[roomId] = 'loading';
    const oldHeight = scroller.scrollHeight;
    try {
      await refreshRoom(roomId, 'before');
      await tick();
      if (id === roomId && route.view === 'chat') scroller.scrollTop += scroller.scrollHeight - oldHeight;
      delete earlier[roomId];
    } catch { earlier[roomId] = 'failed'; }
  }
  async function openProjectInfo(projectId: string) {
    if (!$projects[projectId]) await refreshProject(projectId).catch(() => {});
    openDialog('project-sheet');
  }
  // Scroll live chat to the newest message when entering a room without a message anchor.
  $effect(() => {
    if (!$live || route.view !== 'chat' || route.messageId || !room || !chatScroller) return;
    const key = id + ':' + (roomMessages.at(-1)?.id ?? '');
    if (key === lastScrolled) return;
    lastScrolled = key;
    void tick().then(() => { if (chatScroller) chatScroller.scrollTop = chatScroller.scrollHeight; });
  });
  $effect(() => {
    if (route.view === 'chat' && room && $focusPhoneDraft === id) {
      focusPhoneDraft.set(undefined);
      void tick().then(() => document.getElementById('draft-phone')?.focus());
    }
  });
  $effect(() => {
    if (route.view === 'needs' && $returnAttention) {
      const selector = 'attention-' + $returnAttention;
      void tick().then(() => document.getElementById(selector)?.focus({ preventScroll: true }));
    }
  });
</script>

{#snippet top(titleId: string, title: string)}
  <header class="phone-top bar">
    <h1 id={titleId}>{title}</h1>
    <div class="row row-tight">
      <button class="btn quiet sm" type="button" onclick={() => openDialog('search')}>Search</button>
      {#if $live}
        <button class="btn quiet sm" type="button" onclick={() => openDialog('health')}>Usage</button>
      {:else if titleId === 'needs-title'}
        <button class="btn quiet sm" type="button" onclick={() => openDialog('pair')}>Device</button>
      {/if}
    </div>
  </header>
{/snippet}

{#snippet nav(active: 'needs' | 'today' | 'projects')}
  <nav class="phone-nav" aria-label="Phone navigation">
    {#each [{id:'needs', title:'Needs you'}, {id:'today', title:'Today'}, {id:'projects', title:'Projects'}] as const as item (item.id)}
      <a class="navitem" href={href(item.id)} aria-current={active === item.id ? 'page' : undefined}>
        <Icon name={item.id}/><span>{item.title}</span>
      </a>
    {/each}
  </nav>
{/snippet}

<!-- Live Today shares the phone frame, header and bottom bar of the other tabs. -->
<main class="device-stage" hidden={!['needs','projects','chat', ...($live ? ['today'] : [])].includes(route.view)}>
  <div class="device">
    <section class="phone-screen" hidden={route.view !== 'needs'} aria-labelledby="needs-title">
      {@render top('needs-title', 'Needs you')}
      <div class="phone-scroll hero">
        <p class="eyebrow">{dayLabel(snapshot.observedAt)}, {zoneLabel(snapshot.observedAt)}</p>
        {#if triage}<p class="muted body-sm">{triage}.</p>
        {:else if !snapshot.attention.length}<p class="meta">Nothing needs your attention right now.</p>{/if}
        {#each groups as group (group.kind)}
          {@const items = snapshot.attention.filter(item => item.kind === group.kind).sort((a,b) => a.at.localeCompare(b.at))}
          {#if items.length}<p class="section-label">{group.title}</p>{/if}
          {#each items as item (item.id)}
            <button id={'attention-' + item.id} class="attention" class:blocker={item.kind === 'blocker'} class:lead={item.kind === 'decision'} type="button" onclick={() => openSource(item)}>
              <span class="spread"><span class={'status ' + attentionClass[item.kind]}>{item.label}</span><time class="meta mono" datetime={item.at}>{timeLabel(item.at)}</time></span>
              <span class="headline">{item.title}</span>
              <span class="meta">{item.subtitle}</span>
            </button>
          {/each}
        {/each}
      </div>
      {@render nav('needs')}
    </section>

    <section class="phone-screen" hidden={route.view !== 'projects'} aria-labelledby="projects-title">
      {@render top('projects-title', 'Projects')}
      <div class="phone-scroll stack">
        <p class="meta spread"><span>{$live ? 'This host' : 'Synthetic workspace'}</span><span>{countLabel(snapshot.projects.length, 'project')}</span></p>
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
      {@render nav('projects')}
    </section>

    {#if $live}
      <section class="phone-screen" hidden={route.view !== 'today'} aria-labelledby="today-title">
        {@render top('today-title', 'Today')}
        <div class="phone-scroll hero"><Today {snapshot} framed/></div>
        {@render nav('today')}
      </section>
    {/if}

    <section class="phone-screen" hidden={route.view !== 'chat'} aria-labelledby="chat-title">
      {#if room}
        {@const page = room.page}
        {@const project = snapshot.projects.find(p => p.id === page.projectId)}
        {@const isTask = 'taskId' in page.identity}
        {@const taskId = 'taskId' in page.identity ? page.identity.taskId : ''}
        <header class="phone-top">
          <div class="spread">
            <a class="btn quiet sm bleed-l" href={href($live && !isTask ? 'projects' : 'needs')}><Icon name="back"/>{$live && !isTask ? 'Projects' : 'Needs you'}</a>
            <div class="row row-tight">
              {#if $live}<button class="btn quiet sm" type="button" onclick={() => void openProjectInfo(page.projectId)}>Project</button>{/if}
              <button class="btn quiet sm" type="button" onclick={() => openDialog('search')}>Search</button>
            </div>
          </div>
          <div class="spread spread-end">
            <div class="chat-heading"><p class="eyebrow">{project?.title} / {isTask ? 'Task' : 'Project'}</p><h1 id="chat-title">{isTask && $live ? taskId : page.title}</h1>
              {#if isTask && $live && page.title !== taskId}<p class="muted body-sm clamp-2" title={page.title}>{page.title}</p>{/if}</div>
            <span class={'status ' + statusClass[page.status]}>{statusLabel[page.status]}</span>
          </div>
        </header>
        <div class="phone-scroll turns" aria-label={page.title + ' timeline'} bind:this={chatScroller}>
          <ConversationStatus {source} loaded exact={!!route.messageId} retry={retrySource}/>
          {#if room.before || page.firstUnreadId}
            <div class="spread">
              {#if room.before}<button class="btn quiet sm xs bleed-l" type="button" onclick={loadEarlier} disabled={earlier[id] === 'loading'}>{earlier[id] === 'loading' ? 'Loading earlier messages' : earlier[id] === 'failed' ? 'Retry earlier messages' : 'Load earlier'}</button>{/if}
              {#if page.firstUnreadId}<a class="btn quiet sm xs" href={href('chat', id, page.firstUnreadId)}>Jump to unread</a>{/if}
            </div>
          {/if}
          {#if earlier[id] === 'failed'}<p class="receipt" role="status">Earlier messages couldn’t be loaded.</p>{/if}
          {#each roomMessages as message (message.id)}
            {#if message.id === page.firstUnreadId}
              <div class="crumb">First unread at {timeLabel(message.at)}</div>
            {/if}
            <Message {message} surface="phone" context={page.projectId} conversationId={id}/>
          {:else}<p class="meta">{$live ? 'No messages yet. Send a message below.' : 'No messages yet. You can write a local draft below.'}</p>{/each}
          {#if !$live && page.receipts?.length}
            <div><button class="btn sm" type="button" onclick={() => openDialog('receipts')}>Fixture delivery receipts</button></div>
          {/if}
        </div>
        <Composer {id} title={page.title} mode="phone" task={isTask} working={page.status === 'working'} projectSheet={$live || page.projectId === $focus.project} queued={page.receipts?.filter(receipt => receipt.status === 'queued').length}/>
      {:else}
        <header class="phone-top bar"><h1 id="chat-title">Conversation</h1><a class="btn sm" href={href('needs')}>Needs you</a></header>
        <div class="phone-scroll"><ConversationStatus {source} loaded={false} exact={!!route.messageId} retry={retrySource}/></div>
      {/if}
    </section>
  </div>
</main>
