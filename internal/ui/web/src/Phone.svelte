<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Message from './Message.svelte';
  import Composer from './Composer.svelte';
  import Today from './Today.svelte';
  import NeedsList from './NeedsList.svelte';
  import ProjectList from './ProjectList.svelte';
  import Usage from './Usage.svelte';
  import DecisionNote from './DecisionNote.svelte';
  import ConversationStatus from './ConversationStatus.svelte';
  import OutgoingBubbles from './OutgoingBubbles.svelte';
  import { answeredByRoom, focus, isAttentionAnswered, live, projects, refreshProject, rooms, refreshRoom, sentByRoom } from './api';
  import type { ConversationSource } from './api';
  import { needsCount } from './attention';
  import { backLink, conversationHeaderStatus, dayDividerBefore, focusPhoneDraft, go, href, isReplyToRead, openAtNewestReply, openDialog, returnAttention, statusClass, statusLabel, timeLabel, wide } from './state';
  import type { Route } from './state';
  import type { Snapshot } from './types';

  let { snapshot, route, source, retrySource }: { snapshot: Snapshot; route: Route; source: ConversationSource; retrySource: () => void } = $props();
  let id = $derived(route.conversationId ?? $focus.task);
  let room = $derived($rooms[id]);
  let roomMessages = $derived(room?.items.filter(m => !m.surface) ?? []);
  // From 700 px live mode shows every screen beside the workspace rail, so this shell steps aside.
  let shown = $derived(!($live && $wide) && ['needs', 'projects', 'chat', ...($live ? ['today', 'usage'] : [])].includes(route.view));
  let waitingCount = $derived(needsCount(snapshot.attention.filter(item => !(item.kind !== 'ready' && isAttentionAnswered(item.conversationId, item.at, $answeredByRoom, $sentByRoom, $rooms)))));
  const BOTTOM_THRESHOLD = 48;
  function isAtBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD;
  }
  function isFarFromBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight > el.clientHeight;
  }
  let chatScroller = $state<HTMLDivElement>();
  let earlier = $state<Record<string, 'loading' | 'failed'>>({});
  let showJumpLatest = $state(false);
  let stickToBottom = true;
  let lastRoomId = '';
  let lastMessageId = '';

  function onChatScroll() {
    if (!chatScroller) return;
    stickToBottom = isAtBottom(chatScroller);
    showJumpLatest = isFarFromBottom(chatScroller);
  }

  function jumpToLatest() {
    if (!chatScroller) return;
    chatScroller.scrollTop = chatScroller.scrollHeight;
    stickToBottom = true;
    showJumpLatest = false;
  }

  async function loadEarlier() {
    const scroller = chatScroller;
    const roomId = id;
    if (!scroller || !room?.before || earlier[roomId] === 'loading') return;
    earlier[roomId] = 'loading';
    stickToBottom = false;
    const oldHeight = scroller.scrollHeight;
    try {
      await refreshRoom(roomId, 'before');
      await tick();
      if (id === roomId && route.view === 'chat') {
        scroller.scrollTop += scroller.scrollHeight - oldHeight;
        stickToBottom = isAtBottom(scroller);
        showJumpLatest = isFarFromBottom(scroller);
      }
      delete earlier[roomId];
    } catch { earlier[roomId] = 'failed'; }
  }
  async function openProjectInfo(projectId: string) {
    if (!$projects[projectId]) await refreshProject(projectId).catch(() => {});
    openDialog('project-sheet');
  }
  // Land at the newest turn when opening a live room without a message anchor, and stick to the
  // bottom on subsequent turns only if the user was already at the bottom.
  $effect(() => {
    if (!$live || !shown || route.view !== 'chat') {
      lastRoomId = '';
      lastMessageId = '';
      stickToBottom = true;
      showJumpLatest = false;
      return;
    }
    if (route.messageId || !room || !chatScroller) return;
    const lastOut = ($sentByRoom[id] ?? []).at(-1);
    const outKey = lastOut ? `${lastOut.actionId}:${lastOut.status}` : '';
    const newestId = (roomMessages.at(-1)?.id ?? '') + '|' + outKey;
    const switchedRoom = lastRoomId !== id;
    if (!switchedRoom && lastMessageId === newestId) return;
    const updatedOutgoing = !switchedRoom && outKey !== lastMessageId.split('|')[1] && !!outKey;
    lastRoomId = id;
    lastMessageId = newestId;
    if (switchedRoom || updatedOutgoing) {
      stickToBottom = true;
    } else if (!stickToBottom) {
      return;
    }
    const targetRoom = id;
    const openNewest = switchedRoom && !updatedOutgoing && ($openAtNewestReply === id || isReplyToRead(id, snapshot.attention));
    const newestAgentId = openNewest ? [...roomMessages].reverse().find(m => m.role === 'assistant')?.id : undefined;
    if ($openAtNewestReply === id) openAtNewestReply.set(undefined);
    void tick().then(() => {
      if (!chatScroller || id !== targetRoom) return;
      if (newestAgentId) {
        const el = document.getElementById('phone-' + newestAgentId);
        if (el) {
          chatScroller.scrollTop = Math.max(0, chatScroller.scrollTop + el.getBoundingClientRect().top - chatScroller.getBoundingClientRect().top - 8);
          stickToBottom = isAtBottom(chatScroller);
          showJumpLatest = isFarFromBottom(chatScroller);
          return;
        }
      }
      if (stickToBottom) {
        chatScroller.scrollTop = chatScroller.scrollHeight;
      }
      showJumpLatest = isFarFromBottom(chatScroller);
    });
  });
  $effect(() => {
    if (route.view === 'chat' && room && $focusPhoneDraft === id) {
      focusPhoneDraft.set(undefined);
      void tick().then(() => document.getElementById('draft-phone')?.focus());
    }
  });
  $effect(() => {
    if (route.view === 'needs' && $returnAttention) {
      const selector = ($wide && $live ? 'wide-attention-' : 'attention-') + $returnAttention;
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
        <a class="btn quiet sm" href={href('usage')} aria-current={route.view === 'usage' ? 'page' : undefined}>Usage</a>
      {:else if titleId === 'needs-title'}
        <button class="btn quiet sm" type="button" onclick={() => openDialog('pair')}>Device</button>
      {/if}
    </div>
  </header>
{/snippet}

{#snippet nav(active: 'needs' | 'today' | 'projects' | undefined)}
  <nav class="phone-nav" aria-label="Phone navigation">
    {#each [{id:'needs', title:'Needs you'}, {id:'today', title:'Today'}, {id:'projects', title:'Projects'}] as const as item (item.id)}
      <a class="navitem" href={href(item.id)} aria-current={active === item.id ? 'page' : undefined}>
        <span class="nav-icon-wrap"><Icon name={item.id}/>{#if item.id === 'needs' && waitingCount > 0}<span class="nav-badge count wait">{waitingCount}</span>{/if}</span><span>{item.title}</span>
      </a>
    {/each}
  </nav>
{/snippet}

<!-- Live Today and Usage share the header and bottom bar of the other tabs. Only the fixture
     preview draws the phone frame, live mode is full bleed at every width. -->
<main class="device-stage" class:framed={!$live} hidden={!shown}>
  <div class="device">
    <section class="phone-screen" hidden={route.view !== 'needs'} aria-labelledby="needs-title">
      {@render top('needs-title', 'Needs you')}
      <div class="phone-scroll hero"><div class="phone-column"><NeedsList {snapshot} idPrefix="attention-"/></div></div>
      {@render nav('needs')}
    </section>

    <section class="phone-screen" hidden={route.view !== 'projects'} aria-labelledby="projects-title">
      {@render top('projects-title', 'Projects')}
      <div class="phone-scroll"><div class="phone-column"><ProjectList {snapshot}/></div></div>
      {@render nav('projects')}
    </section>

    {#if $live}
      <section class="phone-screen" hidden={route.view !== 'today'} aria-labelledby="today-title">
        {@render top('today-title', 'Today')}
        <div class="phone-scroll hero"><div class="phone-column"><Today {snapshot} framed/></div></div>
        {@render nav('today')}
      </section>
      <section class="phone-screen" hidden={route.view !== 'usage'} aria-labelledby="usage-title">
        {@render top('usage-title', 'Usage')}
        <div class="phone-scroll hero"><div class="phone-column">{#if route.view === 'usage' && shown}<Usage {snapshot}/>{/if}</div></div>
        {@render nav(undefined)}
      </section>
    {/if}

    <section class="phone-screen" hidden={route.view !== 'chat'} aria-labelledby="chat-title">
      {#if room}
        {@const page = room.page}
        {@const project = snapshot.projects.find(p => p.id === page.projectId)}
        {@const isTask = 'taskId' in page.identity}
        {@const taskId = 'taskId' in page.identity ? page.identity.taskId : ''}
        {@const decisionItem = snapshot.attention.find(a => a.conversationId === id && a.kind !== 'ready')}
        {@const decisionAnswered = !!decisionItem && isAttentionAnswered(id, decisionItem.at, $answeredByRoom, $sentByRoom, $rooms)}
        {@const hdrStatus = conversationHeaderStatus(id, page.status, snapshot.attention, decisionAnswered)}
        <header class="phone-top chat-top">
          <div class="spread">
            <a class="btn quiet sm bleed-l" href={$live ? $backLink.href : href('needs')}><Icon name="back"/>{$live ? $backLink.label : 'Needs you'}</a>
            <div class="row row-tight">
              {#if $live}<button class="btn quiet sm" type="button" aria-controls="project-sheet" onclick={() => void openProjectInfo(page.projectId)}>Tasks &amp; notes</button>{/if}
              <button class="btn quiet sm" type="button" onclick={() => openDialog('search')}>Search</button>
            </div>
          </div>
          <div class="spread chat-title-row">
            <h1 id="chat-title" class="truncate" title={page.title}>{isTask && $live ? taskId : page.title}</h1>
            <span class={'status ' + hdrStatus.cls}>{hdrStatus.label}</span>
          </div>
        </header>
        <div class="phone-scroll turns" aria-label={page.title + ' timeline'} bind:this={chatScroller} onscroll={onChatScroll}>
          <ConversationStatus {source} loaded exact={!!route.messageId} retry={retrySource}/>
          {#if room.before || page.firstUnreadId}
            <div class="spread">
              {#if room.before}<button class="btn quiet sm xs bleed-l" type="button" onclick={loadEarlier} disabled={earlier[id] === 'loading'}>{earlier[id] === 'loading' ? 'Loading earlier messages' : earlier[id] === 'failed' ? 'Retry earlier messages' : 'Load earlier'}</button>{/if}
              {#if page.firstUnreadId}<a class="btn quiet sm xs" href={href('chat', id, page.firstUnreadId)}>Jump to unread</a>{/if}
            </div>
          {/if}
          {#if earlier[id] === 'failed'}<p class="receipt" role="status">Earlier messages couldn’t be loaded.</p>{/if}
          {#each roomMessages as message, idx (message.id)}
            {@const divider = $live ? dayDividerBefore(roomMessages, idx, snapshot.observedAt) : ''}
            {#if divider}
              <div class="day-divider" role="separator" aria-label={divider}><span>{divider}</span></div>
            {/if}
            {#if message.id === page.firstUnreadId}
              <div class="crumb">First unread at {timeLabel(message.at)}</div>
            {/if}
            <Message {message} surface="phone" context={page.projectId} conversationId={id} sender={isTask && taskId ? taskId : (project?.title ?? page.projectId)}/>
          {:else}{#if !($sentByRoom[id]?.length || page.receipts?.some(r => r.status === 'queued'))}<p class="meta">{$live ? 'No messages yet. Send a message below.' : 'No messages yet. You can write a local draft below.'}</p>{/if}{/each}
          {#if $live}<OutgoingBubbles roomId={id} items={roomMessages} receipts={page.receipts ?? []}/>{/if}
          {#if !$live && page.receipts?.length}
            <div><button class="btn sm" type="button" onclick={() => openDialog('receipts')}>Fixture delivery receipts</button></div>
          {/if}
        </div>
        {#if $live && showJumpLatest}
          <button type="button" class="btn sm jump-latest" onclick={jumpToLatest}>Jump to latest</button>
        {/if}
        {#if $live && page.status !== 'closed'}<DecisionNote {snapshot} conversationId={id}/>{/if}
        {#if $live && page.status === 'closed'}
          <footer class="closed-bar" role="status">
            <span class="meta">This task is closed.</span>
            <a class="btn quiet sm xs" href={href('chat', page.projectId)}>Open project chat</a>
          </footer>
        {:else}
          <Composer {id} title={page.title} mode="phone" task={isTask} working={page.status === 'working'} projectSheet={$live || page.projectId === $focus.project} queued={page.receipts?.filter(receipt => receipt.status === 'queued').length}/>
        {/if}
      {:else}
        <header class="phone-top bar"><h1 id="chat-title">Conversation</h1><a class="btn sm" href={href('needs')}>Needs you</a></header>
        <div class="phone-scroll"><ConversationStatus {source} loaded={false} exact={!!route.messageId} retry={retrySource}/></div>
      {/if}
    </section>
  </div>
</main>
