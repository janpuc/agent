<script lang="ts">
  import { tick } from 'svelte';
  import { answeredByRoom, focus, isAttentionAnswered, live, refreshRoom, rooms, sentByRoom } from './api';
  import Composer from './Composer.svelte';
  import ConversationStatus from './ConversationStatus.svelte';
  import OutgoingBubbles from './OutgoingBubbles.svelte';
  import type { ConversationSource } from './api';
  import Message from './Message.svelte';
  import Diff from './Diff.svelte';
  import Board from './Board.svelte';
  import Icon from './Icon.svelte';
  import NeedsList from './NeedsList.svelte';
  import ProjectList from './ProjectList.svelte';
  import Today from './Today.svelte';
  import Usage from './Usage.svelte';
  import DecisionNote from './DecisionNote.svelte';
  import { conversationHeaderStatus, dayDividerBefore, href, isReplyToRead, openAtNewestReply, openDialog, pages, percentLabel, split, statusClass, statusLabel, wide } from './state';
  import { needsCount } from './attention';
  import type { Route } from './state';
  import type { ProjectDetail, Snapshot } from './types';

  let { route, snapshot, project, reviewPreset, source, retrySource }: {
    route: Route; snapshot: Snapshot; project?: ProjectDetail; reviewPreset: 'review' | 'parallel';
    source: ConversationSource; retrySource: () => void;
  } = $props();
  let projectId = $derived($focus.main);
  let taskId = $derived(route.view === 'parallel' && route.conversationId ? route.conversationId : $focus.task);
  let main = $derived($rooms[projectId]);
  let aside = $derived($rooms[taskId]);
  let diff = $derived(project?.diffs[0]);
  let usage = $derived(project?.usage);
  // From 700 px the four top level pages sit beside the rail. From 1050 px chats open three-pane
  // (rail + project chat + context), between 700 and 1049 px chats open two-pane (rail + active chat).
  let page = $derived($live && $wide && (pages as readonly string[]).includes(route.view) ? route.view as typeof pages[number] : undefined);
  let compactWork = $derived($live && $wide && !$split);
  const pageTitles = { needs: 'Needs you', today: 'Today', projects: 'Projects', usage: 'Usage' };
  let shownView = $derived(['review','parallel','board','focus'].includes(route.view) || !!page);
  const panes = [{ id:'review', title:'Diff' }, { id:'parallel', title:'Task chat' }, { id:'board', title:'Board' }] as const;
  // Live mode has no diff source, so its context pane offers the task chat and the board.
  let shownPanes = $derived($live ? panes.filter(pane => pane.id !== 'review') : panes);
  let exitFocus = $derived<'board' | 'review' | 'parallel'>($live && reviewPreset === 'review' ? 'board' : reviewPreset);
  let asideTaskId = $derived(aside && 'taskId' in aside.page.identity ? aside.page.identity.taskId : '');
  let asideClosed = $derived(!!(aside && aside.page.status === 'closed'));
  let hideMainComposer = $derived($live && route.view === 'parallel' && !asideClosed);
  let asideItems = $derived(aside?.items.filter(m => !m.surface && !m.relatedTaskId && ($live || m.role !== 'system')) ?? []);

  // Live panes open on the newest turn, stick to the bottom only if the user was already there,
  // keep their place when earlier turns load above, and load earlier turns on request.
  const BOTTOM_THRESHOLD = 48;
  function isAtBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD;
  }
  function isFarFromBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight > el.clientHeight;
  }
  let mainScroller = $state<HTMLDivElement>();
  let asideScroller = $state<HTMLDivElement>();
  let earlier = $state<Record<string, 'loading' | 'failed'>>({});
  let showJump = $state<Record<'main' | 'aside', boolean>>({ main: false, aside: false });
  const paneStick: Record<'main' | 'aside', boolean> = { main: true, aside: true };
  const paneRoom: Record<'main' | 'aside', string> = { main: '', aside: '' };
  const paneLast: Record<'main' | 'aside', string> = { main: '', aside: '' };

  function onPaneScroll(pane: 'main' | 'aside', scroller: HTMLDivElement | undefined) {
    if (!scroller) return;
    paneStick[pane] = isAtBottom(scroller);
    showJump[pane] = isFarFromBottom(scroller);
  }

  function jumpToLatest(pane: 'main' | 'aside', scroller: HTMLDivElement | undefined) {
    if (!scroller) return;
    scroller.scrollTop = scroller.scrollHeight;
    paneStick[pane] = true;
    showJump[pane] = false;
  }

  async function loadEarlier(pane: 'main' | 'aside', roomId: string, scroller: HTMLDivElement | undefined) {
    if (!scroller || !$rooms[roomId]?.before || earlier[roomId] === 'loading') return;
    earlier[roomId] = 'loading';
    paneStick[pane] = false;
    const oldHeight = scroller.scrollHeight;
    try {
      await refreshRoom(roomId, 'before');
      await tick();
      scroller.scrollTop += scroller.scrollHeight - oldHeight;
      paneStick[pane] = isAtBottom(scroller);
      showJump[pane] = isFarFromBottom(scroller);
      delete earlier[roomId];
    } catch { earlier[roomId] = 'failed'; }
  }
  function toNewest(pane: 'main' | 'aside', active: boolean, roomId: string, scroller: HTMLDivElement | undefined, last: string | undefined, messages: readonly import('./types').Message[]) {
    if (!$live || !active || !scroller) {
      paneRoom[pane] = '';
      paneLast[pane] = '';
      paneStick[pane] = true;
      showJump[pane] = false;
      return;
    }
    if (route.messageId || !last) return;
    const switchedRoom = paneRoom[pane] !== roomId;
    if (!switchedRoom && paneLast[pane] === last) return;
    const addedOutgoing = !switchedRoom && last.split('|')[1] !== paneLast[pane].split('|')[1] && !!last.split('|')[1];
    paneRoom[pane] = roomId;
    paneLast[pane] = last;
    if (switchedRoom || addedOutgoing) {
      paneStick[pane] = true;
    } else if (!paneStick[pane]) {
      return;
    }
    const openNewest = switchedRoom && !addedOutgoing && ($openAtNewestReply === roomId || isReplyToRead(roomId, snapshot.attention));
    const newestAgentId = openNewest ? [...messages].reverse().find(m => m.role === 'assistant')?.id : undefined;
    if ($openAtNewestReply === roomId) openAtNewestReply.set(undefined);
    const prefix = pane === 'aside' ? 'side-' : 'work-';
    void tick().then(() => {
      if (!scroller || paneRoom[pane] !== roomId) return;
      if (newestAgentId) {
        const el = document.getElementById(prefix + newestAgentId);
        if (el) {
          scroller.scrollTop = Math.max(0, scroller.scrollTop + el.getBoundingClientRect().top - scroller.getBoundingClientRect().top - 8);
          paneStick[pane] = isAtBottom(scroller);
          showJump[pane] = isFarFromBottom(scroller);
          return;
        }
      }
      if (paneStick[pane]) {
        scroller.scrollTop = scroller.scrollHeight;
      }
      showJump[pane] = isFarFromBottom(scroller);
    });
  }
  function outKey(roomId: string): string {
    const lastOut = ($sentByRoom[roomId] ?? []).at(-1);
    return lastOut ? `${lastOut.actionId}:${lastOut.status}` : '';
  }
  $effect(() => { toNewest('main', shownView && !page && !route.view.startsWith('review'), projectId, mainScroller, (main?.items.at(-1)?.id ?? '') + '|' + outKey(projectId), main?.items ?? []); });
  $effect(() => { toNewest('aside', shownView && route.view === 'parallel', taskId, asideScroller, (aside?.items.at(-1)?.id ?? '') + '|' + outKey(taskId), asideItems); });
  function isConvAnswered(convId: string): boolean {
    const item = snapshot.attention.find(a => a.conversationId === convId && a.kind !== 'ready');
    return !!item && isAttentionAnswered(convId, item.at, $answeredByRoom, $sentByRoom, $rooms);
  }
  let mainHeaderStatus = $derived(main ? conversationHeaderStatus(projectId, main.page.status, snapshot.attention, isConvAnswered(projectId)) : undefined);
  let asideHeaderStatus = $derived(aside ? conversationHeaderStatus(taskId, aside.page.status, snapshot.attention, isConvAnswered(taskId)) : undefined);
</script>

{#snippet more(pane: 'main' | 'aside', roomId: string, scroller: HTMLDivElement | undefined)}
  <button class="btn quiet sm xs bleed-l" type="button" onclick={() => loadEarlier(pane, roomId, scroller)} disabled={earlier[roomId] === 'loading'}>{earlier[roomId] === 'loading' ? 'Loading earlier messages' : earlier[roomId] === 'failed' ? 'Retry earlier messages' : 'Load earlier'}</button>
{/snippet}

<main class="work-stage" hidden={!shownView}>
  <div class="work" class:focus={route.view === 'focus'} class:paged={!!page} class:compact={compactWork}>
    <aside class="rail" aria-label="Workspace navigation">
      <nav aria-label="Workspace views">
        <button class="navitem" type="button" aria-keyshortcuts="Meta+K Control+K" onclick={() => openDialog('palette')}><span>Commands</span><kbd aria-hidden="true">⌘K</kbd></button>
        <a class="navitem" href={href('needs')} aria-current={page === 'needs' ? 'page' : undefined}><span>Needs you</span><span class="count wait">{needsCount(snapshot.attention)}</span></a>
        <a class="navitem" href={href('today')} aria-current={page === 'today' ? 'page' : undefined}><span>Today</span>{#if !$live}<span class="count">{snapshot.today.changes.length}</span>{/if}</a>
        <a class="navitem" href={href('projects')} aria-current={page === 'projects' ? 'page' : undefined}><span>Projects</span></a>
        {#if $live}<a class="navitem" href={href('usage')} aria-current={page === 'usage' ? 'page' : undefined}><span>Usage</span></a>
          <button class="navitem" type="button" onclick={() => openDialog('search')}><span>Search</span></button>{/if}
        {#if !$live}<button class="navitem" type="button" onclick={() => openDialog('notifications')}><span>Notifications</span><span class="count">{snapshot.notifications.length}</span></button>{/if}
      </nav>
      <section aria-labelledby="rail-projects">
        <p class="rail-heading" id="rail-projects">{$live ? 'Project chats' : 'Pinned projects'}</p>
        {#each snapshot.projects as p (p.id)}
          {#if $live}
            <a class="navitem" href={href('board', p.id)} aria-current={!page && p.id === $focus.project ? 'page' : undefined}><span>{p.title}</span><span class={'rail-dot ' + p.status} aria-label={statusLabel[p.status]}></span></a>
          {:else if p.id === 'workbench'}
            <a class="navitem" href={href('review')} aria-current="page"><span>{p.title}</span><span class="rail-dot working" aria-label="Working"></span></a>
          {:else if p.id === 'scratch'}
            <button class="navitem" type="button" onclick={() => openDialog('capture')}><span>{p.title}</span><span class="meta mono">+</span></button>
          {:else}
            <button class="navitem" type="button" onclick={() => openDialog('blocker')}><span>{p.title}</span><span class={'rail-dot ' + p.status} aria-label={p.status}></span></button>
          {/if}
        {:else}<p class="meta px-1">No pinned projects</p>{/each}
      </section>
      {#if !$live}<section aria-labelledby="rail-views">
        <p class="rail-heading" id="rail-views">Saved layouts</p>
        <a class="navitem" href={href('review')} aria-current={route.view === 'review' || route.view === 'board' ? 'page' : undefined}><span>Review</span></a>
        <a class="navitem" href={href('parallel')} aria-current={route.view === 'parallel' ? 'page' : undefined}><span>Parallel</span></a>
        <a class="navitem" href={href('focus')} aria-current={route.view === 'focus' ? 'page' : undefined}><span>Focus</span></a>
      </section>{/if}
      {#if !$live}<div class="foot">
        {#if usage}
          <button class="health-pill" type="button" onclick={() => openDialog('health')}>
            <span class="spread full-w"><span class="label-xs-strong">Generation {usage.generation}</span>{#if usage.contextPercent !== undefined}<span class="meta">{percentLabel(usage.contextPercent)}</span>{/if}</span>
            {#if usage.contextPercent !== undefined}<progress class="fixture-meter warn" aria-label="Context used" value={usage.contextPercent} max="100"></progress>{/if}
            <span class="meta">{usage.rotationDue ? 'Rotation due' : 'Usage and health'}</span>
          </button>
        {/if}
        <p class="meta px-1">Fixture workspace</p>
      </div>{/if}
    </aside>

    {#if page}
      <section class="page-pane" aria-labelledby="page-title">
        <header class="top"><h1 id="page-title">{pageTitles[page]}</h1></header>
        <div class="page-scroll"><div class="page-body" class:page-grid={page === 'projects' || page === 'usage'}>
          {#if page === 'needs'}<NeedsList {snapshot} idPrefix="wide-attention-"/>
          {:else if page === 'projects'}<ProjectList {snapshot} grid/>
          {:else if page === 'today'}<Today {snapshot} framed/>
          {:else}<Usage {snapshot} wide/>{/if}
        </div></div>
      </section>
    {:else if project}
    <section class="workspace-pane" class:no-composer={hideMainComposer} aria-labelledby="primary-title" hidden={compactWork && route.view === 'parallel'}>
      <header class="top">
        <div class="top-title"><h1 id="primary-title" title={project.project.title}>{project.project.title}</h1>
          {#if mainHeaderStatus}<span class={'status ' + mainHeaderStatus.cls}>{mainHeaderStatus.label}</span>{/if}
        </div>
        <div class="row row-snug">
          {#if main?.page.model}
            {#if $live}<span class="model-label meta" title={'The model of the latest turn, read from the session log. Change it with /model in the Rex tab.'}>{main.page.model.slice(main.page.model.indexOf('/') + 1)}</span>
            {:else}<button type="button" class="btn sm" onclick={() => openDialog('mac-model')}>{main.page.model}</button>{/if}
          {/if}
          {#if compactWork}
            <button type="button" class="btn quiet sm" aria-controls="project-sheet" onclick={() => openDialog('project-sheet')}>Tasks &amp; notes</button>
          {:else if route.view !== 'focus'}<button type="button" class="btn quiet sm narrow-only" onclick={() => {
            document.getElementById('workspace-context')?.scrollIntoView({ block: 'start' });
          }}>Context</button>{/if}
          <a class="btn quiet sm" aria-keyshortcuts={route.view === 'focus' ? 'Escape Meta+Shift+L Control+Shift+L' : 'Meta+Shift+L Control+Shift+L'} href={route.view === 'focus' ? href(exitFocus, $live && exitFocus === 'board' ? projectId : undefined) : href('focus', $live ? projectId : undefined)}>
            {route.view === 'focus' ? 'Exit focus' : 'Focus'} <kbd class="desktop-key" aria-hidden="true">{#if route.view === 'focus'}<span class="sr-only">⎋</span><Icon name="escape"/>{:else}⇧⌘L{/if}</kbd>
          </a>
        </div>
      </header>
      <div class="pane-scroll turns" aria-label="Project conversation" bind:this={mainScroller} onscroll={() => onPaneScroll('main', mainScroller)}>
        <div class="spread">
          {#if $live && main?.before}{@render more('main', projectId, mainScroller)}{:else}<span></span>{/if}
          {#if usage && $live}{#if usage.rotationDue}<span class="meta">Rotation due</span>{/if}
          {:else if usage}<button type="button" class="btn quiet sm xs" onclick={() => openDialog('health')}>Generation {usage.generation}{usage.rotationDue ? ', rotation due' : ''}</button>{/if}
        </div>
        {#each main?.items ?? [] as message, idx (message.id)}
          {@const divider = $live ? dayDividerBefore(main?.items ?? [], idx, snapshot.observedAt) : ''}
          {#if divider}
            <div class="day-divider" role="separator" aria-label={divider}><span>{divider}</span></div>
          {/if}
          <Message {message} surface="work" conversationId={projectId} sender={project.project.title}/>
        {:else}{#if !($sentByRoom[projectId]?.length || main?.page.receipts?.some(r => r.status === 'queued'))}<p class="meta">{$live ? 'No messages yet.' : 'No messages yet. You can write a local draft below.'}</p>{/if}{/each}
        {#if $live}<OutgoingBubbles roomId={projectId} items={main?.items ?? []} receipts={main?.page.receipts ?? []}/>{/if}
      </div>
      {#if $live && showJump.main}
        <button type="button" class="btn sm jump-latest" onclick={() => jumpToLatest('main', mainScroller)}>Jump to latest</button>
      {/if}
      {#if !hideMainComposer}
        {#if $live}<DecisionNote {snapshot} conversationId={projectId}/>{/if}
        <Composer id={projectId} title={project.project.title} mode="work" working={main?.page.status === 'working'}/>
      {/if}
    </section>

    <section class="context" id="workspace-context" aria-label="Context pane" hidden={route.view === 'focus' || (compactWork && route.view !== 'parallel')}>
      <header class="top">
        {#if compactWork}
          <a class="btn quiet sm bleed-l" href={href('board', projectId)}><Icon name="back"/>{project.project.title}</a>
          {#if route.view === 'parallel' && aside && asideHeaderStatus}
            <div class="top-title">
              <h2 id="side-title" class="truncate">{$live && asideTaskId ? asideTaskId : aside.page.title}</h2>
              <span class={'status ' + asideHeaderStatus.cls}>{asideHeaderStatus.label}</span>
            </div>
          {/if}
          <button type="button" class="btn quiet sm" aria-controls="project-sheet" onclick={() => openDialog('project-sheet')}>Tasks &amp; notes</button>
        {:else}
          <div class="segmented" role="group" aria-label="Context view">
            {#each shownPanes as pane (pane.id)}
              <a class="seg-btn" href={href(pane.id)} aria-current={route.view === pane.id ? 'page' : undefined}>{pane.title}</a>
            {/each}
          </div>
          {#if route.view === 'parallel' && aside && asideHeaderStatus}
            <div class="top-title">
              <h2 id="side-title" class="truncate">{$live && asideTaskId ? asideTaskId : aside.page.title}</h2>
              <span class={'status ' + asideHeaderStatus.cls}>{asideHeaderStatus.label}</span>
            </div>
          {:else}
            <span class="meta">{project.project.title}</span>
          {/if}
        {/if}
      </header>
      <section class="context-body stack" hidden={route.view !== 'review'} aria-labelledby="diff-title">
        {#if diff}<Diff {diff}/>{:else}<h2 id="diff-title">Diff</h2><p class="meta">No diff is available for this turn.</p>{/if}
      </section>
      <section class="context-body chat-side" hidden={route.view !== 'parallel'} aria-labelledby="side-title">
        <div class="pane-scroll turns" aria-label="Task conversation" bind:this={asideScroller} onscroll={() => onPaneScroll('aside', asideScroller)}>
          {#if aside}
            {#if $live && asideTaskId && aside.page.title !== asideTaskId}
              <p class="muted body-sm clamp-2" title={aside.page.title}>{aside.page.title}</p>
            {/if}
            <ConversationStatus {source} loaded exact={!!route.messageId} retry={retrySource}/>
            {#if $live && aside.before}<div>{@render more('aside', taskId, asideScroller)}</div>{/if}
            {#each asideItems as message, idx (message.id)}
              {@const divider = $live ? dayDividerBefore(asideItems, idx, snapshot.observedAt) : ''}
              {#if divider}
                <div class="day-divider" role="separator" aria-label={divider}><span>{divider}</span></div>
              {/if}
              <Message {message} surface="side" conversationId={taskId} sender={asideTaskId || project.project.title}/>
            {:else}{#if !($sentByRoom[taskId]?.length || aside.page.receipts?.some(r => r.status === 'queued'))}<p class="meta">{$live ? 'No messages yet.' : 'No messages yet. You can write a local draft below.'}</p>{/if}{/each}
            {#if $live}<OutgoingBubbles roomId={taskId} items={asideItems} receipts={aside.page.receipts ?? []}/>{/if}
          {:else}
            <h2 id="side-title">Task chat</h2>
            <ConversationStatus {source} loaded={false} exact={!!route.messageId} retry={retrySource}/>
          {/if}
        </div>
        {#if $live && showJump.aside}
          <button type="button" class="btn sm jump-latest" onclick={() => jumpToLatest('aside', asideScroller)}>Jump to latest</button>
        {/if}
        {#if aside && $live && aside.page.status !== 'closed'}<DecisionNote {snapshot} conversationId={taskId}/>{/if}
        {#if aside && $live && aside.page.status === 'closed'}
          <footer class="closed-bar" role="status">
            <span class="meta">This task is closed.</span>
            <a class="btn quiet sm xs" href={href('board', aside.page.projectId)}>{compactWork ? 'Open project chat' : 'Open task board'}</a>
          </footer>
        {:else if aside}
          <Composer id={taskId} title={aside.page.title} mode="side" working={aside.page.status === 'working'}/>
        {/if}
      </section>
      <section class="context-body stack" hidden={route.view !== 'board'} aria-labelledby="board-title">
        <Board {project}/>
      </section>
    </section>
    {/if}
  </div>
</main>
