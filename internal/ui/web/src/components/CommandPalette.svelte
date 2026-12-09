<script lang="ts">
  import Icon from './Icon.svelte';
  import { snapshot } from '../api';
  import { actionModal, inspectorOpen, navigate, paletteOpen, route, toggleTheme } from '../state';
  import { splitConvId } from '../format';

  type Entry = {
    id: string;
    label: string;
    kind: string;
    dot?: string;
    icon?: string;
    run: () => void;
  };

  let query = $state('');
  let selected = $state(0);

  const entries = $derived.by(() => {
    const out: Entry[] = [
      { id: 'act-scratch', label: 'New quick scratch', kind: 'Action', icon: 'plus', run: () => actionModal.set({ kind: 'scratch' }) },
      { id: 'act-search', label: 'Search all messages', kind: 'Screen', icon: 'search', run: () => navigate({ screen: 'search' }) },
      { id: 'nav-inbox', label: 'Go to Inbox', kind: 'Screen', icon: 'inbox', run: () => navigate({ screen: 'inbox' }) },
      { id: 'nav-pulse', label: 'Go to Pulse and Usage', kind: 'Screen', icon: 'pulse', run: () => navigate({ screen: 'pulse' }) },
      { id: 'nav-projects', label: 'Go to Projects', kind: 'Screen', icon: 'projects', run: () => navigate({ screen: 'projects' }) },
      { id: 'act-theme', label: 'Toggle dark and light theme', kind: 'Action', icon: 'sun', run: toggleTheme },
    ];
    if ($route.screen === 'chat' && $route.conversationId) {
      const pid = splitConvId($route.conversationId).projectId;
      out.unshift({
        id: 'act-new-task',
        label: `New task in ${pid}`,
        kind: 'Action',
        icon: 'plus',
        run: () => actionModal.set({ kind: 'new-task', projectId: pid }),
      });
      out.push({
        id: 'act-insp',
        label: 'Toggle project details inspector',
        kind: 'Action',
        icon: 'panel',
        run: () => inspectorOpen.update((v) => !v),
      });
    }
    for (const p of $snapshot?.projects ?? []) {
      out.push({
        id: 'p:' + p.id,
        label: p.title,
        kind: p.status === 'working' ? 'Working' : p.status === 'waiting' ? 'Needs you' : 'Project',
        dot: p.status,
        run: () => navigate({ screen: 'chat', conversationId: p.id }),
      });
      for (const t of p.tasks ?? []) {
        out.push({
          id: 't:' + t.conversationId,
          label: `${p.title} / ${t.id}`,
          kind: 'Task',
          dot: t.status,
          run: () => navigate({ screen: 'chat', conversationId: t.conversationId }),
        });
      }
    }
    return out;
  });

  const filtered = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return entries.slice(0, 14);
    return entries.filter((e) => e.label.toLowerCase().includes(q) || e.kind.toLowerCase().includes(q)).slice(0, 14);
  });

  $effect(() => {
    if (selected >= filtered.length) selected = Math.max(0, filtered.length - 1);
  });

  function choose(item: Entry) {
    paletteOpen.set(false);
    query = '';
    item.run();
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      paletteOpen.set(false);
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      selected = (selected + 1) % Math.max(1, filtered.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      selected = (selected - 1 + Math.max(1, filtered.length)) % Math.max(1, filtered.length);
    } else if (e.key === 'Enter' && filtered[selected]) {
      e.preventDefault();
      choose(filtered[selected]);
    }
  }
</script>

{#if $paletteOpen}
  <div class="modal-backdrop" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) paletteOpen.set(false); }}>
    <div class="palette" role="dialog" aria-modal="true" aria-label="Command palette">
      <div class="palette-input-wrap">
        <Icon name="search" size={16} />
        <!-- svelte-ignore a11y_autofocus -->
        <input
          type="text"
          autofocus
          placeholder="Jump to a project, task or action"
          bind:value={query}
          onkeydown={onKeydown}
        />
        <span class="kbd">Esc</span>
      </div>
      <div class="palette-list">
        {#each filtered as item, idx (item.id)}
          <button
            type="button"
            class="palette-item"
            class:selected={idx === selected}
            onmouseenter={() => { selected = idx; }}
            onclick={() => choose(item)}
          >
            {#if item.dot}
              <span class="dot {item.dot}"></span>
            {:else if item.icon}
              <Icon name={item.icon} size={14} />
            {/if}
            <span class="truncate">{item.label}</span>
            <span class="kind">{item.kind}</span>
          </button>
        {/each}
        {#if filtered.length === 0}
          <div class="palette-item">No matches</div>
        {/if}
      </div>
      <div class="palette-foot">
        <span><span class="kbd">↑</span> <span class="kbd">↓</span> Move</span>
        <span><span class="kbd">↵</span> Open</span>
        <span><span class="kbd">Esc</span> Close</span>
      </div>
    </div>
  </div>
{/if}
