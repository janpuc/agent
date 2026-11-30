<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { get } from 'svelte/store';
  import { ensureAnchor, fixtureFocus, focus, health, live, projects, refreshProject, refreshRoom, rooms, snapshot, startFeed } from './api';
  import type { ConversationSource, Focus } from './api';
  import { closeDialogsOnNavigation, go, href, nextTheme, openDialog, readRoute, recordNavigation, route, theme, themeLabel, timeLabel, toggleTheme, updateReady, wide } from './state';
  import type { View } from './state';
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import Phone from './Phone.svelte';
  import Work from './Work.svelte';
  import Today from './Today.svelte';
  import Terminal from './Terminal.svelte';
  import Landing from './Landing.svelte';
  import Dialogs from './Dialogs.svelte';

  let activeProjectId = $derived.by(() => {
    if ($live && $route.view === 'chat' && $route.conversationId) {
      const candidate = $route.conversationId.split('__')[0];
      if ($snapshot?.projects.some(p => p.id === candidate)) return candidate;
    }
    return $focus.project;
  });
  let workbench = $derived($projects[activeProjectId] ?? $projects[$focus.project]);
  let workspaceUnavailable = $state(false);
  let retrying = $state(false);
  let online = $state(navigator.onLine);
  // Losing the network shows the notice at once instead of after the event stream times out, and
  // coming back reconnects by itself.
  function backOnline() {
    online = true;
    if (!$snapshot || $health === 'stale') void connect();
  }
  function wentOffline() {
    online = false;
    if ($snapshot) health.set('stale');
  }
  let source = $state<ConversationSource>('loading');
  let sourceAttempt = $state(0);
  let stopFeed: (() => void) | undefined;
  let previous = $state<'review' | 'parallel'>('review');
  // Fixtures load workbench + both rooms up front. Live mode becomes interactive as soon as
  // snapshot returns so Needs you, Today and Projects never block on project details or chat logs.
  let ready = $derived(!!($snapshot && ($live || (workbench && $rooms[$focus.main] && $rooms[$focus.task]))));

  // Live focus: the project named by the current route, else the oldest waiting project, else the
  // first project. Its task room is the first waiting task, else the project itself.
  function liveFocus(): Focus | undefined {
    const data = $snapshot;
    if (!data || data.mode !== 'live') return undefined;
    const { view, conversationId } = $route;
    const named = conversationId?.split('__')[0];
    const hasNamed = ['chat', 'review', 'parallel', 'board', 'focus'].includes(view) && data.projects.some(p => p.id === named);
    const project = hasNamed ? named! : data.attention[0]?.projectId ?? data.projects[0]?.id;
    if (!project) return undefined;
    const waiting = data.attention.find(item => item.projectId === project && item.conversationId !== project);
    return { project, main: project, task: waiting?.conversationId ?? project };
  }
  $effect(() => {
    const next = liveFocus();
    if (!next) return;
    const current = get(focus);
    if (next.project === current.project && next.task === current.task) return;
    focus.set(next);
    if (!get(projects)[next.project]) void refreshProject(next.project).catch(() => {});
  });
  // Ensure the active project's detail is loaded whenever switching chats in live mode.
  $effect(() => {
    if (!$live || !activeProjectId) return;
    if (!get(projects)[activeProjectId]) void refreshProject(activeProjectId).catch(() => {});
  });
  function focusTurn(target: HTMLElement | null) {
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: 'center' });
  }

  async function openConversation(view: View, id: string, messageId: string | undefined, active: () => boolean) {
    source = !messageId && get(rooms)[id] ? 'ready' : 'loading';
    try {
      const projectId = id.split('__')[0];
      const loads: Promise<unknown>[] = [];
      if (!get(rooms)[id]) loads.push(refreshRoom(id));
      if ($live && view !== 'chat' && projectId && !get(projects)[projectId]) loads.push(refreshProject(projectId));
      if (loads.length) await Promise.all(loads);
      if (!active()) return;
      if (!messageId) { source = 'ready'; return; }
      await ensureAnchor(id, messageId);
      await tick();
      if (!active()) return;
      const domId = (view === 'chat' ? 'phone-' : view === 'parallel' ? 'side-' : 'work-') + messageId;
      let target = document.getElementById(domId);
      if (!target) {
        // Focus updates in a sibling effect when jumping to another project on desktop.
        await tick();
        if (!active()) return;
        target = document.getElementById(domId);
      }
      source = target ? 'ready' : 'missing-turn';
      focusTurn(target);
    } catch {
      if (active()) source = 'unavailable';
    }
  }

  $effect(() => {
    const { view, conversationId, messageId } = $route;
    const retry = sourceAttempt;
    if (!ready) return;
    let active = true;
    const targetProject = conversationId?.split('__')[0] ?? $focus.main;
    // The desktop layouts show the project conversation beside the pane, so it loads too.
    if ($live && desktop.includes(view) && targetProject && !get(rooms)[targetProject]) void refreshRoom(targetProject).catch(() => {});
    if (view === 'chat' || view === 'parallel') {
      void openConversation(view, conversationId ?? $focus.task, messageId, () => active && retry === sourceAttempt);
    } else if ($live && (view === 'board' || view === 'focus') && messageId) {
      void openConversation(view, conversationId ?? $focus.main, messageId, () => active && retry === sourceAttempt);
    } else if (view === 'review' && messageId && workbench?.diffs[0]?.id === messageId) {
      void tick().then(() => { if (active) focusTurn(document.getElementById('diff-title')); });
    }
    return () => { active = false; };
  });
  const desktop = ['review', 'parallel', 'board', 'focus'];
  // Live mode serves only the screens with live data. The landing page, the terminal snapshot and
  // unknown routes go to Needs you, and the fixture diff pane gives way to the board.
  // From 1050 px a chat opens in the Work layout: a project beside its board, a task beside its
  // project. Narrower, the Work routes fall back to the phone chat, so a link works on both.
  const liveViews: readonly View[] = ['needs', 'today', 'projects', 'usage', 'chat', 'parallel', 'board', 'focus'];
  $effect(() => {
    if (!$live) return;
    const { view, conversationId, messageId, unknown } = $route;
    const task = conversationId?.includes('__');
    // A cold start without a link opens Needs you on every width.
    if (!location.hash || location.hash === '#') location.replace(href('needs'));
    else if (unknown || !liveViews.includes(view) && view !== 'review') location.replace(href('needs'));
    else if ($wide && view === 'chat' && conversationId) location.replace(href(task ? 'parallel' : 'board', conversationId, messageId));
    else if ($wide && view === 'review') location.replace(href('board', conversationId, messageId));
    else if (!$wide && desktop.includes(view)) location.replace(conversationId ? href('chat', conversationId, messageId) : href('projects'));
  });
  const nav = [
    {id:'needs',label:'Phone',views:['needs','projects','chat']},
    {id:'review',label:'Mac',views:desktop},
    {id:'today',label:'Today',views:['today']},
    {id:'terminal',label:'Terminal',views:['terminal']}
  ] as const;

  function onRoute() {
    closeDialogsOnNavigation();
    const wanted = readRoute();
    const prev = get(route);
    recordNavigation(prev, wanted);
    route.set(wanted);
    if (wanted.view === 'review' || wanted.view === 'parallel') {
      previous = wanted.view;
      try { localStorage.setItem('agent-cockpit.layout', wanted.view); } catch { /* Layout works without storage. */ }
    }
    if (wanted.view !== prev.view && !(desktop.includes(wanted.view) && desktop.includes(prev.view))) {
      window.scrollTo(0,0);
    }
  }

  async function connect() {
    if (retrying) return;
    retrying = true;
    workspaceUnavailable = false;
    stopFeed?.();
    const feed = startFeed();
    stopFeed = feed.stop;
    try {
      const first = await feed.first;
      if (first.mode === 'live') {
        // In live mode with no explicit hash, always start on Needs you (even on wide screens).
        if (!location.hash || location.hash === '#') {
          route.set({ view: 'needs' });
        }
        return;
      }
      focus.set(fixtureFocus);
      const roomIds = new Set([fixtureFocus.main, fixtureFocus.task, ...Object.keys(get(rooms))]);
      await Promise.all([refreshProject(fixtureFocus.project), ...[...roomIds].map(id => refreshRoom(id))]);
    } catch { workspaceUnavailable = true; }
    finally { retrying = false; }
  }

  onMount(() => {
    void connect();
    onRoute();
    const onPopState = () => closeDialogsOnNavigation();
    window.addEventListener('hashchange', onRoute);
    window.addEventListener('popstate', onPopState);
    return () => {
      stopFeed?.();
      window.removeEventListener('hashchange', onRoute);
      window.removeEventListener('popstate', onPopState);
    };
  });

  function retrySource() { sourceAttempt++; }
  let themeHint = $derived(`Theme ${themeLabel[$theme]}. Switch to ${themeLabel[nextTheme($theme)]}`);

  function shortcuts(e: KeyboardEvent) {
    if (e.isComposing || e.altKey) return;
    if (e.key === 'Escape' && $route.view === 'focus' && !document.querySelector('dialog[open]')) {
      go(previous);
      return;
    }
    if (!e.metaKey && !e.ctrlKey) return;
    if (e.key.toLowerCase() === 'k' && !e.shiftKey) {
      e.preventDefault();
      openDialog('palette');
      return;
    }
    if (document.querySelector('dialog[open]')) return;
    if (e.shiftKey && e.key.toLowerCase() === 'l') {
      e.preventDefault();
      go($route.view === 'focus' ? previous : 'focus');
    } else if (!e.shiftKey && ['1','2','3','4'].includes(e.key) && (e.key !== '4' || $live)) {
      e.preventDefault();
      go((['needs', 'today', 'projects', 'usage'] as const)[Number(e.key) - 1]);
    }
  }
</script>

<svelte:window onkeydown={shortcuts} ononline={backOnline} onoffline={wentOffline}/>

<header class="band" hidden={$live && !$wide && $route.view === 'chat'}>
  <a class="brand" href={$live ? href('needs') : href('home')}><Mark size={22}/>Rex</a>
  <!-- Phone, Mac and Terminal switch preview layouts of the fixtures only, never visible while loading or in live mode. -->
  <nav aria-label="Cockpit screens" hidden={$snapshot?.mode !== 'fixtures'}>
    {#each nav as item (item.id)}
      <a href={href(item.id)} aria-current={(item.views as readonly string[]).includes($route.view) ? 'page' : undefined}>{item.label}</a>
    {/each}
  </nav>
  <button type="button" class="btn iconbtn theme-toggle" onclick={toggleTheme} aria-label={themeHint} title={themeHint}>
    <Icon name={$theme === 'system' ? 'system' : $theme === 'dark' ? 'moon' : 'sun'}/>
  </button>
</header>

{#if ready && $snapshot}
  <div data-cockpit-ready class:live-shell={$live}>
    {#if $updateReady}
      <div class="status-notice update-notice">
        <p class="meta" role="status"><strong>A new version is ready.</strong> Send or copy your draft, then reload.</p>
        <button class="btn quiet sm" type="button" onclick={() => location.reload()}>Reload</button>
      </div>
    {/if}
    {#if !online || $health === 'stale' || workspaceUnavailable}
      <div class="status-notice">
        <p class="meta" role="status" title={$live ? 'The cockpit reconnects by itself when the host answers again.' : 'The fixture source is unreachable.'}><strong>{online ? 'Connection lost' : 'Offline'}</strong>. Data from {timeLabel($snapshot.observedAt)}.</p>
        <button class="btn quiet sm" type="button" onclick={connect} disabled={retrying}>{retrying ? 'Retrying' : 'Retry'}</button>
      </div>
    {/if}
    <Phone snapshot={$snapshot} route={$route} {source} {retrySource}/>
    {#if workbench || $live}<Work project={workbench} snapshot={$snapshot} route={$route} reviewPreset={previous} {source} {retrySource}/>{/if}
    {#if $route.view === 'home'}<Landing/>
    {:else if $route.view === 'today' && !$live}<Today snapshot={$snapshot}/>
    {:else if $route.view === 'terminal'}
      {#if workbench?.terminal}<Terminal terminal={workbench.terminal} projectId={workbench.project.id}/>
      {:else}<main class="loading-shell"><h1>Terminal snapshot</h1><p class="muted">No terminal snapshot was captured for this workspace.</p></main>{/if}
    {/if}
    <Dialogs snapshot={$snapshot} project={workbench}/>
  </div>
{:else}
  <main class="loading-shell">
    {#if $health === 'unavailable' || workspaceUnavailable}
      {#if !online}
        <h1>Offline</h1>
        <p class="muted" role="status">This device has no network. The cockpit loads again once it reconnects.</p>
      {:else if $live}
        <h1>Cockpit unavailable</h1>
        <p class="muted" role="status">The cockpit on this host did not answer. Retry the connection, or check <code>agent ui</code> on the host.</p>
      {:else}
        <h1>Preview unavailable</h1>
        <p class="muted" role="status">Start the local fixture server, then retry the connection.</p>
      {/if}
      <button class="btn sm" type="button" onclick={connect} disabled={retrying}>{retrying ? 'Retrying' : 'Retry connection'}</button>
    {:else}
      <p class="meta" role="status">{$snapshot?.mode === 'fixtures' ? 'Loading synthetic workspace' : 'Loading workspace'}</p>
    {/if}
  </main>
{/if}
