<script lang="ts">
  import Icon from './Icon.svelte';
  import { searchConversations } from '../api';
  import { navigate, theme, toggleTheme } from '../state';
  import { formatClock, dayDividerLabel } from '../format';
  import type { SearchHit } from '../types';

  let query = $state('');
  let hits = $state<SearchHit[]>([]);
  let partial = $state(false);
  let searching = $state(false);
  let searched = $state(false);
  let errText = $state('');
  let timer: ReturnType<typeof setTimeout> | undefined;

  function onInput(val: string) {
    query = val;
    clearTimeout(timer);
    const trimmed = val.trim();
    if (trimmed.length < 2) {
      hits = [];
      searched = false;
      errText = '';
      return;
    }
    timer = setTimeout(() => { void runSearch(trimmed); }, 200);
  }

  async function runSearch(q: string) {
    searching = true;
    errText = '';
    try {
      const res = await searchConversations(q);
      if (query.trim() === q) {
        hits = res.hits ?? [];
        partial = !!res.partial;
        searched = true;
      }
    } catch {
      errText = 'Search could not reach the server.';
    }
    searching = false;
  }
</script>

<header class="stage-head">
  <div class="head-left">
    <div class="head-title-wrap">
      <div class="head-title">Search</div>
    </div>
  </div>
  <div class="head-actions">
    <button type="button" class="btn icon mobile-only" aria-label="Switch theme" onclick={toggleTheme}>
      <Icon name={$theme === 'dark' ? 'sun' : 'moon'} size={16} />
    </button>
  </div>
</header>

<div class="page-scroll">
  <div class="page-inner">
    <div class="search-bar-wrap">
      <span class="icon-lead"><Icon name="search" size={15} /></span>
      <!-- svelte-ignore a11y_autofocus -->
      <input
        class="search-bar"
        type="search"
        autofocus
        placeholder="Search messages across all projects and tasks"
        value={query}
        oninput={(e) => onInput((e.currentTarget as HTMLInputElement).value)}
      />
    </div>

    {#if errText}
      <div class="empty-card"><p>{errText}</p></div>
    {:else if searching}
      <div class="empty-card"><p>Searching</p></div>
    {:else if searched && hits.length === 0}
      <div class="empty-card">
        <Icon name="search" size={22} />
        <h3>No matches</h3>
        <p>Nothing matched "{query.trim()}" in recent project or task transcripts.</p>
      </div>
    {:else if hits.length > 0}
      <section>
        <div class="section-label">
          <span>{hits.length} {hits.length === 1 ? 'match' : 'matches'}{partial ? ' (partial)' : ''}</span>
        </div>
        <div class="surface-list">
          {#each hits as hit (hit.conversationId + ':' + hit.messageId)}
            <button
              type="button"
              class="search-hit-row"
              onclick={() => navigate({ screen: 'chat', conversationId: hit.conversationId, scrollMode: 'message', targetMessageId: hit.messageId })}
            >
              <div class="inbox-meta">
                <span class="project-name mono truncate">{hit.projectId}{hit.taskId ? ` / ${hit.taskId}` : ''}</span>
                <span class="msg-time">{dayDividerLabel(hit.at)} {formatClock(hit.at)}</span>
              </div>
              <span class="search-snippet">{hit.snippet}</span>
            </button>
          {/each}
        </div>
      </section>
    {:else}
      <div class="empty-card">
        <Icon name="search" size={22} />
        <h3>Search every conversation</h3>
        <p>Type at least two characters to search across all 17 projects and open or closed tasks.</p>
      </div>
    {/if}
  </div>
</div>
