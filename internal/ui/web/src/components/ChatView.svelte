<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import MessageItem from './MessageItem.svelte';
  import Inspector from './Inspector.svelte';
  import {
    answeredByRoom,
    closeTask,
    discardSent,
    isAttentionAnswered,
    loadEarlier,
    loadProject,
    openConversation,
    openProject,
    projects,
    restartProject,
    restartTask,
    rooms,
    sendMessage,
    sentByRoom,
    snapshot,
  } from '../api';
  import {
    actionModal,
    drafts,
    focusMode,
    goBackFromChat,
    inspectorOpen,
    navigate,
    route,
    showToast,
  } from '../state';
  import {
    dayDividerLabel,
    dayKey,
    formatClock,
    formatElapsed,
    livePhaseLabel,
    shortModel,
    splitConvId,
  } from '../format';

  let { conversationId }: { conversationId: string } = $props();

  let scroller: HTMLDivElement | undefined = $state();
  let loading = $state(false);
  let loadingOlder = $state(false);
  let showJumpLatest = $state(false);
  let stickBottom = $state(true);
  let nowTick = $state(Date.now());
  let lastLoadedConv = '';
  let lastCount = 0;

  $effect(() => {
    const id = setInterval(() => { nowTick = Date.now(); }, 1000);
    return () => clearInterval(id);
  });

  const parsed = $derived(splitConvId(conversationId));
  const projectId = $derived(parsed.projectId);
  const taskId = $derived(parsed.taskId);
  const room = $derived($rooms[conversationId]);
  const messages = $derived(room?.items ?? []);
  const outgoing = $derived($sentByRoom[conversationId] ?? []);
  const page = $derived(room?.page);
  const projectSnap = $derived($snapshot?.projects.find((p) => p.id === projectId));
  const projectDetail = $derived($projects[projectId]);

  const speakerName = $derived(taskId ?? projectId);
  const displayTitle = $derived(taskId ?? projectId);
  const liveInfo = $derived(page?.live ?? (taskId ? projectSnap?.tasks?.find((t) => t.id === taskId)?.live : projectSnap?.live));
  const isWorking = $derived(page?.status === 'working' || liveInfo?.state === 'working');
  const isClosed = $derived(page?.status === 'closed');
  const isStopped = $derived(page?.status === 'stopped');
  const modelLabel = $derived(shortModel(page?.model ?? liveInfo?.model ?? projectSnap?.model));
  const contextPct = $derived(liveInfo?.contextPercent);

  const openDecision = $derived.by(() => {
    const att = ($snapshot?.attention ?? []).find((a) => a.conversationId === conversationId && a.kind !== 'ready');
    if (!att) return null;
    const answered = isAttentionAnswered(conversationId, att.at, $answeredByRoom, $sentByRoom, $rooms);
    return { ...att, answered };
  });

  const draftText = $derived($drafts[conversationId] ?? '');
  const composerRows = $derived.by(() => {
    const narrow = typeof window !== 'undefined' && window.innerWidth < 768;
    const cols = narrow ? 32 : 60;
    const cap = narrow ? 5 : 9;
    const lines = draftText.split('\n');
    const approx = lines.reduce((sum, l) => sum + Math.max(1, Math.ceil(l.length / cols)), 0);
    return Math.min(cap, Math.max(1, approx));
  });

  function onComposerFocus() {
    if (!stickBottom || !scroller) return;
    const snap = () => { if (scroller && stickBottom) scroller.scrollTop = scroller.scrollHeight; };
    setTimeout(snap, 120);
    setTimeout(snap, 320);
  }

  function setDraft(val: string) {
    drafts.update((all) => ({ ...all, [conversationId]: val }));
  }

  $effect(() => {
    const cid = conversationId;
    const pid = projectId;
    if (!cid || cid === lastLoadedConv) return;
    lastLoadedConv = cid;
    lastCount = 0;
    stickBottom = true;
    showJumpLatest = false;
    loading = !$rooms[cid];
    void (async () => {
      await Promise.all([
        openConversation(cid, 30),
        $projects[pid] ? Promise.resolve(null) : loadProject(pid),
      ]);
      loading = false;
      await tick();
      positionOnOpen();
    })();
  });

  function positionOnOpen() {
    if (!scroller) return;
    const r = $route;
    if (r.scrollMode === 'message' && r.targetMessageId) {
      const el = scroller.querySelector(`#msg-${CSS.escape(r.targetMessageId)}`);
      if (el) {
        el.scrollIntoView({ block: 'center' });
        stickBottom = false;
        return;
      }
    }
    if (r.scrollMode === 'latest-reply') {
      const lastAgent = [...messages].reverse().find((m) => m.role === 'assistant');
      if (lastAgent) {
        const el = scroller.querySelector(`#msg-${CSS.escape(lastAgent.id)}`);
        if (el) {
          el.scrollIntoView({ block: 'start' });
          stickBottom = false;
          updateScrollFlags();
          return;
        }
      }
    }
    scroller.scrollTop = scroller.scrollHeight;
    stickBottom = true;
    showJumpLatest = false;
  }

  $effect(() => {
    const count = messages.length + outgoing.length;
    if (count > lastCount && lastCount > 0 && stickBottom && scroller) {
      void tick().then(() => {
        if (scroller && stickBottom) scroller.scrollTop = scroller.scrollHeight;
      });
    }
    lastCount = count;
  });

  function updateScrollFlags() {
    if (!scroller) return;
    const gap = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    stickBottom = gap < 60;
    showJumpLatest = gap > Math.max(360, scroller.clientHeight * 0.7);
  }

  async function onLoadEarlier() {
    if (!scroller || loadingOlder) return;
    loadingOlder = true;
    const prevHeight = scroller.scrollHeight;
    const prevTop = scroller.scrollTop;
    const added = await loadEarlier(conversationId, 30);
    await tick();
    if (added > 0 && scroller) {
      scroller.scrollTop = prevTop + (scroller.scrollHeight - prevHeight);
    }
    loadingOlder = false;
  }

  function jumpToLatest() {
    if (!scroller) return;
    scroller.scrollTo({ top: scroller.scrollHeight, behavior: 'smooth' });
    stickBottom = true;
    showJumpLatest = false;
  }

  async function handleSend(steer = false) {
    const text = draftText.trim();
    if (!text) return;
    setDraft('');
    stickBottom = true;
    const res = await sendMessage(conversationId, text, steer);
    await tick();
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
    if (res.status === 'failed') {
      showToast(res.reason ?? 'Send failed', 'err');
    }
  }

  function onComposerKeydown(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      void handleSend(false);
    }
  }

  async function onCloseTask() {
    if (!taskId) return;
    const res = await closeTask(projectId, taskId);
    showToast(res.ok ? `Close requested for ${taskId}` : res.message, res.ok ? 'ok' : 'err');
  }

  async function onRestartTarget() {
    const res = taskId
      ? await restartTask(projectId, taskId)
      : isStopped
        ? await openProject(projectId)
        : await restartProject(projectId);
    showToast(res.ok ? (isStopped ? 'Starting agent' : 'Restart requested') : res.message, res.ok ? 'ok' : 'err');
  }
</script>

<header class="stage-head">
  <div class="head-left">
    <button type="button" class="btn icon mobile-only" aria-label="Back" onclick={goBackFromChat}>
      <Icon name="back" size={18} />
    </button>
    <div class="head-title-wrap">
      <div class="head-title">
        <span class="dot {isWorking ? 'working' : openDecision && !openDecision.answered ? 'waiting' : isClosed || isStopped ? 'closed' : 'idle'}"></span>
        {#if taskId}
          <button type="button" class="crumb-link desktop-only" onclick={() => navigate({ screen: 'chat', conversationId: projectId })}>
            {projectId} /
          </button>
        {/if}
        <span class="truncate">{displayTitle}</span>
      </div>
      <div class="head-sub">
        {#if taskId}
          <span class="mobile-only">{projectId}</span>
        {/if}
        {#if isWorking}
          <span class="truncate">{livePhaseLabel(liveInfo?.phase, liveInfo?.activeTools)}{liveInfo?.startedAt ? ` ${formatElapsed(liveInfo.startedAt, nowTick)}` : ''}</span>
        {:else if isClosed}
          <span>Closed task</span>
        {:else if isStopped}
          <span>Stopped</span>
        {:else if modelLabel}
          <span class="mono truncate">{modelLabel}</span>
        {:else}
          <span>Ready</span>
        {/if}
        {#if contextPct !== undefined}
          <span class="mono nums">ctx {contextPct}%</span>
        {/if}
      </div>
    </div>
  </div>

  <div class="head-actions">
    {#if !taskId}
      <button type="button" class="btn sm desktop-only" title="New task" onclick={() => actionModal.set({ kind: 'new-task', projectId })}>
        <Icon name="plus" size={14} />
        <span>Task</span>
      </button>
    {:else if !isClosed}
      <button type="button" class="btn sm desktop-only" title="Close task" onclick={onCloseTask}>
        <Icon name="check" size={14} />
        <span>Close</span>
      </button>
    {/if}
    <button type="button" class="btn icon desktop-only" title={isStopped ? 'Start agent' : 'Restart session'} aria-label="Restart session" onclick={onRestartTarget}>
      <Icon name={isStopped ? 'play' : 'refresh'} size={15} />
    </button>
    <button
      type="button"
      class="btn icon desktop-only"
      class:active={$focusMode}
      title="Focus mode"
      aria-label="Toggle focus mode"
      onclick={() => focusMode.update((v) => !v)}
    >
      <Icon name="focus" size={15} />
    </button>
    <button
      type="button"
      class="btn sm"
      class:active={$inspectorOpen}
      title="Inspector (⌘I)"
      onclick={() => inspectorOpen.update((v) => !v)}
    >
      <Icon name="panel" size={15} />
      <span class="desktop-only">Details</span>
    </button>
  </div>
</header>

<div class="chat-body">
  <div class="chat-column">
    <div class="chat-scroll-wrap">
    <div class="chat-scroll" bind:this={scroller} onscroll={updateScrollFlags}>
      <div class="chat-stream">
        {#if room?.before}
          <div class="load-earlier-wrap">
            <button type="button" class="btn subtle sm" disabled={loadingOlder} onclick={onLoadEarlier}>
              {loadingOlder ? 'Loading' : 'Load earlier messages'}
            </button>
          </div>
        {/if}

        {#if loading && messages.length === 0}
          <div class="empty-card">
            <p>Loading conversation</p>
          </div>
        {:else if messages.length === 0 && outgoing.length === 0}
          <div class="empty-card">
            <Icon name="chat" size={24} />
            <h3>{displayTitle}</h3>
            <p>No messages yet. Send a prompt below to start working with this agent.</p>
          </div>
        {:else}
          {#each messages as msg, i (msg.id)}
            {@const prevDay = i > 0 ? dayKey(messages[i - 1].at) : ''}
            {@const curDay = dayKey(msg.at)}
            {#if curDay && curDay !== prevDay}
              <div class="day-divider">{dayDividerLabel(msg.at)}</div>
            {/if}
            <MessageItem
              message={msg}
              speaker={speakerName}
              highlighted={$route.targetMessageId === msg.id}
            />
          {/each}

          {#each outgoing as item (item.actionId)}
            <div class="msg-user-wrap">
              <div class="msg-user-bubble" class:failed={item.status === 'failed' || item.status === 'uncertain'}>
                {item.text}
              </div>
              <div class="msg-user-meta nums">
                <span>{formatClock(item.at)}</span>
                {#if item.status === 'sending'}
                  <span>Sending</span>
                {:else if item.status === 'queued'}
                  <span class="ok-text">{item.steer ? 'Interrupt queued' : 'Queued'}</span>
                {:else if item.status === 'delivered'}
                  <span class="ok-text">Delivered</span>
                {:else}
                  <span class="err-text">{item.reason ?? 'Failed'}</span>
                  <button type="button" class="btn sm subtle" onclick={() => sendMessage(conversationId, item.text, item.steer, item.actionId)}>Retry</button>
                  <button type="button" class="btn sm" onclick={() => discardSent(conversationId, item.actionId)}>Discard</button>
                {/if}
              </div>
            </div>
          {/each}
        {/if}

        {#if isWorking}
          <div class="live-work-card" aria-live="polite">
            <div class="live-work-top">
              <span class="head-title">
                <span class="dot working"></span>
                <span>{livePhaseLabel(liveInfo?.phase, liveInfo?.activeTools)}</span>
              </span>
              <span class="mono nums">
                {#if liveInfo?.steps}step {liveInfo.steps} {/if}
                {liveInfo?.startedAt ? formatElapsed(liveInfo.startedAt, nowTick) : ''}
              </span>
            </div>
            {#if liveInfo?.recentTools?.length}
              <div class="live-work-tools">
                {#each liveInfo.recentTools as t, idx (idx)}
                  <span>{t}</span>
                {/each}
              </div>
            {/if}
            <div class="shimmer-bar"></div>
          </div>
        {/if}

        {#if openDecision}
          <div class="inbox-card" class:decision={!openDecision.answered} class:answered={openDecision.answered}>
            <div class="inbox-meta">
              {#if openDecision.answered}
                <span class="pill working"><Icon name="check" size={12} />Answer sent, waiting for the agent</span>
              {:else}
                <span class="pill waiting"><span class="dot decision"></span>Decision needed</span>
              {/if}
              <span class="mono nums">{formatClock(openDecision.at)}</span>
            </div>
            <p class="inbox-title">{openDecision.title}</p>
          </div>
        {/if}
      </div>
    </div>

    {#if showJumpLatest}
      <button type="button" class="jump-latest" onclick={jumpToLatest}>
        <Icon name="arrow-down" size={14} />
        <span>Jump to latest</span>
      </button>
    {/if}
    </div>

    <div class="composer-dock">
      {#if isClosed}
        <div class="closed-bar">
          <span>This task is closed.</span>
          <button type="button" class="btn subtle sm" onclick={() => navigate({ screen: 'chat', conversationId: projectId })}>
            Open {projectId} chat
          </button>
        </div>
      {:else}
        <form class="composer-box" onsubmit={(e) => { e.preventDefault(); void handleSend(false); }}>
          <textarea
            rows={composerRows}
            placeholder="Message {displayTitle}"
            value={draftText}
            onfocus={onComposerFocus}
            oninput={(e) => setDraft((e.currentTarget as HTMLTextAreaElement).value)}
            onkeydown={onComposerKeydown}
          ></textarea>
          <div class="composer-foot">
            <span class="composer-hint truncate">
              {#if isWorking}
                <span class="desktop-only">Queues until current step ends</span>
                <span class="mobile-only">Queues next</span>
              {:else}
                <span class="desktop-only">⌘↵ to send</span>
                <span class="mobile-only">Ready</span>
              {/if}
            </span>
            <div class="composer-btns">
              {#if isWorking}
                <button
                  type="button"
                  class="btn amber sm"
                  disabled={!draftText.trim()}
                  onclick={() => handleSend(true)}
                  title="Send as an interrupt right after the active tool"
                >
                  <Icon name="zap" size={13} />
                  <span>Interrupt</span>
                </button>
              {/if}
              <button type="submit" class="btn primary sm" disabled={!draftText.trim()}>
                <Icon name="send" size={13} />
                <span>Send</span>
              </button>
            </div>
          </div>
        </form>
      {/if}
    </div>
  </div>

  {#if $inspectorOpen}
    <Inspector {projectId} {taskId} detail={projectDetail} />
  {/if}
</div>
