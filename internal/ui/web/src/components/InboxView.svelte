<script lang="ts">
  import Icon from './Icon.svelte';
  import { answeredByRoom, isAttentionAnswered, rooms, sendMessage, sentByRoom, snapshot } from '../api';
  import { actionModal, navigate, showToast, theme, toggleTheme } from '../state';
  import { splitAttention } from '../attention';
  import { cleanPreview, formatClock, formatElapsed, formatTodayHeading, livePhaseLabel } from '../format';

  let quickReplies = $state<Record<string, string>>({});
  let sendingId = $state<string>('');
  let tick = $state(Date.now());

  $effect(() => {
    const id = setInterval(() => { tick = Date.now(); }, 1000);
    return () => clearInterval(id);
  });

  const allItems = $derived($snapshot?.attention ?? []);
  const split = $derived(splitAttention(allItems));

  const openDecisions = $derived(
    split.decisions.filter((a) => !isAttentionAnswered(a.conversationId, a.at, $answeredByRoom, $sentByRoom, $rooms))
  );
  const answeredDecisions = $derived(
    split.decisions.filter((a) => isAttentionAnswered(a.conversationId, a.at, $answeredByRoom, $sentByRoom, $rooms))
  );
  const replies = $derived(split.replies);

  const workingNow = $derived.by(() => {
    const out: Array<{ convId: string; title: string; phase: string; startedAt?: string; steps?: number }> = [];
    for (const p of $snapshot?.projects ?? []) {
      if (p.status === 'working' || p.live?.state === 'working') {
        out.push({
          convId: p.id,
          title: p.title,
          phase: livePhaseLabel(p.live?.phase, p.live?.activeTools),
          startedAt: p.live?.startedAt,
          steps: p.live?.steps,
        });
      }
      for (const t of p.tasks ?? []) {
        if (t.status === 'working' || t.live?.state === 'working') {
          out.push({
            convId: t.conversationId,
            title: `${p.title} / ${t.id}`,
            phase: livePhaseLabel(t.live?.phase, t.live?.activeTools),
            startedAt: t.live?.startedAt,
            steps: t.live?.steps,
          });
        }
      }
    }
    return out;
  });

  async function submitQuickReply(convId: string) {
    const text = (quickReplies[convId] ?? '').trim();
    if (!text || sendingId) return;
    sendingId = convId;
    const res = await sendMessage(convId, text, false);
    sendingId = '';
    if (res.status === 'queued' || res.status === 'delivered') {
      quickReplies = { ...quickReplies, [convId]: '' };
      showToast('Answer sent', 'ok');
    } else {
      showToast(res.reason ?? 'Could not send answer', 'err');
    }
  }
</script>

<header class="stage-head">
  <div class="head-left">
    <div class="head-title-wrap">
      <div class="head-title">Inbox</div>
    </div>
  </div>
  <div class="head-actions">
    <button type="button" class="btn subtle sm" onclick={() => actionModal.set({ kind: 'scratch' })}>
      <Icon name="plus" size={14} />
      <span>Scratch</span>
    </button>
    <button type="button" class="btn icon mobile-only" aria-label="Switch theme" onclick={toggleTheme}>
      <Icon name={$theme === 'dark' ? 'sun' : 'moon'} size={16} />
    </button>
  </div>
</header>

<div class="page-scroll">
  <div class="page-inner">
    <div class="page-hero">
      <div>
        <h1>{formatTodayHeading()}</h1>
        <p class="subtitle">
          {#if openDecisions.length === 0 && replies.length === 0}
            Nothing waiting on you right now.
          {:else}
            {openDecisions.length} {openDecisions.length === 1 ? 'decision' : 'decisions'} and {replies.length} {replies.length === 1 ? 'reply' : 'replies'} waiting.
          {/if}
        </p>
      </div>
    </div>

    {#if workingNow.length > 0}
      <section>
        <div class="section-label">
          <span>Working right now</span>
          <span class="nums">{workingNow.length}</span>
        </div>
        <div class="surface-list">
          {#each workingNow as w (w.convId)}
            <button type="button" class="list-row clickable" onclick={() => navigate({ screen: 'chat', conversationId: w.convId })}>
              <div class="project-row-left">
                <span class="dot working"></span>
                <div class="head-title-wrap">
                  <span class="project-name">{w.title}</span>
                  <span class="project-meta">{w.phase}{w.steps ? `, step ${w.steps}` : ''}</span>
                </div>
              </div>
              {#if w.startedAt}
                <span class="pill working mono nums">{formatElapsed(w.startedAt, tick)}</span>
              {/if}
            </button>
          {/each}
        </div>
      </section>
    {/if}

    {#if openDecisions.length > 0}
      <section>
        <div class="section-label">
          <span>Decisions</span>
          <span class="nums">{openDecisions.length}</span>
        </div>
        <div class="inbox-stack">
          {#each openDecisions as item (item.id)}
            <article class="inbox-card decision">
              <div class="inbox-meta">
                <span class="pill waiting"><span class="dot decision"></span>Decision needed</span>
                <span class="mono nums">{item.subtitle} {formatClock(item.at)}</span>
              </div>
              <p class="inbox-title">{cleanPreview(item.title)}</p>
              <form class="quick-reply-row" onsubmit={(e) => { e.preventDefault(); void submitQuickReply(item.conversationId); }}>
                <input
                  class="quick-reply-input"
                  type="text"
                  placeholder="Reply directly or open thread"
                  value={quickReplies[item.conversationId] ?? ''}
                  oninput={(e) => { quickReplies = { ...quickReplies, [item.conversationId]: (e.currentTarget as HTMLInputElement).value }; }}
                />
                <button
                  type="submit"
                  class="btn primary sm"
                  disabled={!(quickReplies[item.conversationId] ?? '').trim() || sendingId === item.conversationId}
                >
                  Send
                </button>
                <button
                  type="button"
                  class="btn subtle sm"
                  onclick={() => navigate({ screen: 'chat', conversationId: item.conversationId, scrollMode: 'bottom' })}
                >
                  Open
                </button>
              </form>
            </article>
          {/each}
        </div>
      </section>
    {/if}

    {#if replies.length > 0}
      <section>
        <div class="section-label">
          <span>Replies to read</span>
          <span class="nums">{replies.length}</span>
        </div>
        <div class="inbox-stack">
          {#each replies as item (item.id)}
            <button
              type="button"
              class="inbox-card ready clickable"
              onclick={() => navigate({ screen: 'chat', conversationId: item.conversationId, scrollMode: 'latest-reply' })}
            >
              <div class="inbox-meta">
                <span class="pill working"><span class="dot ready"></span>Reply ready</span>
                <span class="mono nums">{item.subtitle} {formatClock(item.at)}</span>
              </div>
              <p class="inbox-title">{cleanPreview(item.title)}</p>
            </button>
          {/each}
        </div>
      </section>
    {/if}

    {#if answeredDecisions.length > 0}
      <section>
        <div class="section-label">
          <span>Answered</span>
          <span class="nums">{answeredDecisions.length}</span>
        </div>
        <div class="inbox-stack">
          {#each answeredDecisions as item (item.id)}
            <button
              type="button"
              class="inbox-card answered clickable"
              onclick={() => navigate({ screen: 'chat', conversationId: item.conversationId })}
            >
              <div class="inbox-meta">
                <span class="pill working"><Icon name="check" size={12} />Answer sent</span>
                <span class="mono nums">{item.subtitle}</span>
              </div>
              <p class="inbox-title">{cleanPreview(item.title)}</p>
            </button>
          {/each}
        </div>
      </section>
    {/if}

    {#if openDecisions.length === 0 && replies.length === 0 && answeredDecisions.length === 0 && workingNow.length === 0}
      <div class="empty-card">
        <Icon name="check" size={26} />
        <h3>All clear</h3>
        <p>Every agent is quiet and no approvals or unread replies are waiting on you.</p>
        <button type="button" class="btn subtle sm" onclick={() => navigate({ screen: 'projects' })}>
          Browse projects
        </button>
      </div>
    {/if}
  </div>
</div>
