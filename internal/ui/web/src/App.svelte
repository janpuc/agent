<script lang="ts">
  import { onMount } from 'svelte';
  import Sidebar from './components/Sidebar.svelte';
  import MobileNav from './components/MobileNav.svelte';
  import InboxView from './components/InboxView.svelte';
  import PulseView from './components/PulseView.svelte';
  import ProjectsView from './components/ProjectsView.svelte';
  import ChatView from './components/ChatView.svelte';
  import SearchView from './components/SearchView.svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import ActionModal from './components/ActionModal.svelte';
  import NoteReader from './components/NoteReader.svelte';
  import { connectEvents, health, loadSnapshot, resumeConnection } from './api';
  import {
    actionModal,
    activeNote,
    focusMode,
    inspectorOpen,
    paletteOpen,
    parseHash,
    route,
    sidebarOpen,
    toast,
    updateReady,
  } from './state';

  let ready = $state(false);

  onMount(() => {
    const onHash = () => {
      route.set(parseHash(location.hash));
      paletteOpen.set(false);
    };
    window.addEventListener('hashchange', onHash);

    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen.update((v) => !v);
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'i') {
        if ($route.screen === 'chat') {
          e.preventDefault();
          inspectorOpen.update((v) => !v);
        }
      } else if ((e.metaKey || e.ctrlKey) && e.key === '\\') {
        e.preventDefault();
        sidebarOpen.update((v) => !v);
      } else if (e.key === 'Escape') {
        if ($activeNote) activeNote.set(null);
        else if ($actionModal.kind !== 'closed') actionModal.set({ kind: 'closed' });
        else if ($paletteOpen) paletteOpen.set(false);
      }
    };
    window.addEventListener('keydown', onKey);

    let disconnect: (() => void) | undefined;
    void loadSnapshot().then(() => {
      ready = true;
      disconnect = connectEvents(() => ($route.screen === 'chat' ? ($route.conversationId ?? '') : ''));
    });

    return () => {
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener('keydown', onKey);
      disconnect?.();
    };
  });
</script>

<div class="shell" data-cockpit-ready={ready ? '1' : undefined}>
  {#if $sidebarOpen && !$focusMode}
    <Sidebar />
  {/if}

  <main class="stage">
    {#if $updateReady}
      <div class="top-notice">
        <span>A new version of Rex is ready.</span>
        <button type="button" class="btn primary sm" onclick={() => location.reload()}>Reload</button>
      </div>
    {:else if $health === 'stale'}
      <div class="top-notice stale">
        <span>Connection paused. Showing last received state.</span>
        <button type="button" class="btn subtle sm" onclick={() => resumeConnection()}>Retry</button>
      </div>
    {:else if $health === 'unavailable'}
      <div class="top-notice stale">
        <span>Could not reach Rex on aether.</span>
        <button type="button" class="btn subtle sm" onclick={() => resumeConnection()}>Retry</button>
      </div>
    {/if}

    {#if $route.screen === 'inbox'}
      <InboxView />
    {:else if $route.screen === 'pulse'}
      <PulseView />
    {:else if $route.screen === 'projects'}
      <ProjectsView />
    {:else if $route.screen === 'search'}
      <SearchView />
    {:else if $route.screen === 'chat' && $route.conversationId}
      <ChatView conversationId={$route.conversationId} />
    {:else}
      <InboxView />
    {/if}

    {#if $route.screen !== 'chat'}
      <MobileNav />
    {/if}
  </main>
</div>

<CommandPalette />
<ActionModal />
<NoteReader />

{#if $toast}
  <div class="toast {$toast.tone}" role="status" aria-live="polite">{$toast.text}</div>
{/if}
