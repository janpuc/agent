<script lang="ts">
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import { focus, live, projects, refreshProject, refreshRoom, rooms, searchConversations } from './api';
  import { ageLabel, captureDraft, closeDialogsOnNavigation, countLabel, dismiss, drafts, go, highlightParts, href, jumpToPhoneDraft, messageActions, nextTheme, openDialog, openSource, percentLabel, plainText, dayTimeLabel, route, searchTimeLabel, snippet, statusClass, statusLabel, theme, themeLabel, timeLabel, toggleTheme, wide, windowLabel } from './state';
  import type { Pool, ProjectDetail, SearchHit, Snapshot } from './types';
  import type { View } from './state';
  let { snapshot, project }: { snapshot: Snapshot; project?: ProjectDetail } = $props();
  let captureShown = $state(false);
  let replyShown = $state(false);
  let replyDraft = $state('');
  let devicePreview = $state<'offline' | 'expired'>();
  let snoozed = $state(false);
  let query = $state('');
  let search = $state('');
  let searchInit = false;
  $effect(() => {
    if (!searchInit) {
      searchInit = true;
      search = $live ? '' : 'snapshot';
      mention = $live ? '' : 'snap';
    }
  });
  let mention = $state('');
  let choice = $state<number>();
  let copyStatus = $state('');
  let task = $derived($rooms[$focus.task]);
  let blocker = $derived(snapshot.attention.find(item => item.kind === 'blocker'));
  let activeTarget = $derived($route.conversationId ?? $focus.task);
  let excerpt = $derived($messageActions?.message);
  $effect(() => { if ($messageActions) copyStatus = ''; });
  let projectTitle = $derived(project?.project.title ?? ($focus.project || ($live ? 'All projects' : 'Workspace')));
  let usage = $derived(project?.usage);
  // One card per subscription, its windows as rows.
  let subscriptions = $derived(Object.entries((usage?.pools ?? []).reduce<Record<string, Pool[]>>((all, pool) =>
    ({ ...all, [pool.name]: [...(all[pool.name] ?? []), pool] }), {})));
  let receipts = $derived($rooms[activeTarget]?.page.receipts ?? []);
  let initialModel = $derived($rooms[$focus.main]?.page.model);
  type PaletteItem = { key: string; title: string; description: string; keywords?: string; goTo?: View; conversationId?: string; dialog?: string; action?: () => void };
  const commands: PaletteItem[] = [
    {key:'f-parallel',title:'Open task beside chat',description:'Terminal preview',goTo:'parallel'},
    {key:'f-review',title:'Show latest diff',description:'Workbench turn 11',goTo:'review'},
    {key:'f-today',title:'Go to Today',description:'Across all projects',goTo:'today'},
    {key:'f-capture',title:'New scratch task',description:'Save an idea in Scratch',dialog:'capture'},
    {key:'f-needs',title:'Go to Needs you',description:'Open blockers and decisions',goTo:'needs'},
    {key:'f-projects',title:'Open projects',description:'Across all projects',goTo:'projects'},
    {key:'f-board',title:'Show task board',description:'Review Workbench tasks and requests',goTo:'board'},
    {key:'f-focus',title:'Focus on chat',description:'Hide the second pane',goTo:'focus'},
    {key:'f-terminal',title:'Show terminal snapshot',description:'Captured output only',goTo:'terminal'},
    {key:'f-search',title:'Search conversations',description:'Find turns in the loaded index',dialog:'search'},
    {key:'f-notifications',title:'Notifications',description:'Review unread items',dialog:'notifications'},
    {key:'f-health',title:'Usage and session health',description:'Workbench usage and health',dialog:'health'},
    {key:'f-pair',title:'Device pairing preview',description:'See how pairing works',dialog:'pair'}
  ];
  let liveCommands = $derived.by<PaletteItem[]>(() => {
    const items: PaletteItem[] = [];
    const seenTasks = new Set<string>();
    for (const p of snapshot.projects) {
      const convId = p.conversationId ?? p.id;
      items.push({
        key: 'proj-' + p.id,
        title: p.title,
        description: `Project chat, ${statusLabel[p.status]}`,
        goTo: $wide ? 'board' : 'chat',
        conversationId: convId,
      });
    }
    for (const a of snapshot.attention) {
      if (!a.conversationId.includes('__') || seenTasks.has(a.conversationId)) continue;
      seenTasks.add(a.conversationId);
      const taskId = a.conversationId.slice(a.conversationId.lastIndexOf('__') + 2);
      items.push({
        key: 'task-' + a.conversationId,
        title: taskId,
        description: `${a.projectId} task, ${a.label}`,
        goTo: $wide ? 'parallel' : 'chat',
        conversationId: a.conversationId,
      });
    }
    for (const [projId, detail] of Object.entries($projects)) {
      for (const t of detail.tasks) {
        if (t.column === 'closed' || !t.conversationId || seenTasks.has(t.conversationId)) continue;
        seenTasks.add(t.conversationId);
        items.push({
          key: 'task-' + t.conversationId,
          title: t.id,
          description: `${projId} task, ${statusLabel[t.status]}`,
          goTo: $wide ? 'parallel' : 'chat',
          conversationId: t.conversationId,
        });
      }
    }
    items.push(
      {key:'s-needs',title:'Go to Needs you',description:'Waiting tasks and open decisions',goTo:'needs'},
      {key:'s-today',title:'Go to Today',description:'Schedules across all projects',goTo:'today'},
      {key:'s-projects',title:'Open projects',description:'Browse and chat with projects',goTo:'projects'},
      {key:'s-search',title:'Search conversations',description:'Find turns in recent chats',dialog:'search'},
      {key:'s-usage',title:'Go to Usage',description:'How much of each subscription is used',goTo:'usage'}
    );
    if ($wide) {
      items.push({
        key: 'a-focus',
        title: $route.view === 'focus' ? 'Exit focus mode' : 'Focus on chat',
        description: $route.view === 'focus' ? 'Show the context pane again' : 'Hide the context pane',
        keywords: 'focus layout zen',
        action: () => go($route.view === 'focus' ? 'board' : 'focus', $focus.project),
      });
    }
    items.push(
      {key:'a-theme-cycle',title:'Switch theme',description:`Currently ${themeLabel[$theme]}, next ${themeLabel[nextTheme($theme)]}`,keywords:'theme appearance color mode',action:() => toggleTheme()},
      {key:'a-theme-dark',title:'Dark theme',description:$theme === 'dark' ? 'Currently active' : 'Switch appearance to dark',keywords:'theme dark night',action:() => theme.set('dark')},
      {key:'a-theme-light',title:'Light theme',description:$theme === 'light' ? 'Currently active' : 'Switch appearance to light',keywords:'theme light day',action:() => theme.set('light')},
      {key:'a-theme-system',title:'System theme',description:$theme === 'system' ? 'Currently active' : 'Match device appearance',keywords:'theme system auto',action:() => theme.set('system')}
    );
    return items;
  });
  let available = $derived($live ? liveCommands : commands);
  let matches = $derived(query.trim()
    ? available.filter(item => (item.title + ' ' + item.description + ' ' + (item.keywords ?? '')).toLowerCase().includes(query.trim().toLowerCase())).slice(0, 20)
    : available.slice(0, 12));
  let paletteLoading = false;
  function loadPaletteTasks() {
    if (!$live || paletteLoading) return;
    const missing = snapshot.projects.map(p => p.id).filter(id => !$projects[id]);
    if (!missing.length) return;
    paletteLoading = true;
    void Promise.allSettled(missing.map(id => refreshProject(id))).finally(() => { paletteLoading = false; });
  }
  let clientFound = $derived<SearchHit[]>(Object.values($rooms).flatMap(({page,items}) => items.filter(message => {
    if (message.surface || !search.trim()) return false;
    return [message.heading, message.decision?.title, message.markdown].some(text => text?.toLowerCase().includes(search.trim().toLowerCase()));
  }).map(message => {
    const taskId = 'taskId' in page.identity ? page.identity.taskId : undefined;
    const label = $live ? (taskId ? `${page.projectId} / ${taskId}` : page.projectId) : page.title;
    const text = plainText(message.decision?.title ?? message.markdown);
    return {
      conversationId: page.id,
      projectId: page.projectId,
      taskId,
      label,
      messageId: message.id,
      at: message.at,
      heading: message.heading,
      snippet: snippet(text, search.trim()),
    };
  }))
    .sort((a, b) => b.at.localeCompare(a.at) || a.conversationId.localeCompare(b.conversationId) || a.messageId.localeCompare(b.messageId))
    .slice(0, 20));

  let serverHits = $state<SearchHit[]>([]);
  let serverPartial = $state(false);
  let searching = $state(false);
  let searchMode = $state<'idle' | 'server' | 'offline'>('idle');
  let searchError = $state('');

  $effect(() => {
    const term = search.trim();
    if (!$live) {
      serverHits = [];
      serverPartial = false;
      searching = false;
      searchMode = 'idle';
      searchError = '';
      return;
    }
    const len = [...term].length;
    if (len < 2) {
      serverHits = [];
      serverPartial = false;
      searching = false;
      searchMode = 'idle';
      searchError = '';
      return;
    }
    if (len > 120) {
      serverHits = [];
      serverPartial = false;
      searching = false;
      searchMode = 'idle';
      searchError = 'Search query must be 120 characters or fewer.';
      return;
    }
    searchError = '';
    if (!navigator.onLine) {
      searching = false;
      searchMode = 'offline';
      serverPartial = false;
      return;
    }
    searching = true;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      void searchConversations(term, controller.signal).then(res => {
        if (controller.signal.aborted) return;
        serverHits = res.hits;
        serverPartial = res.partial;
        searchMode = 'server';
        searching = false;
      }, () => {
        if (controller.signal.aborted) return;
        searchMode = 'offline';
        serverPartial = false;
        searching = false;
      });
    }, 140);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  let displayHits = $derived($live && searchMode === 'server' ? serverHits : ($live && [...search.trim()].length < 2 ? [] : clientFound));

  // Client fallback index: load recent project rooms only if offline fallback is needed.
  let indexing = $state(false);
  function loadIndex() {
    if (!$live || indexing || !navigator.onLine) return;
    const missing = snapshot.projects.flatMap(p => p.conversationId && !$rooms[p.conversationId] ? [p.conversationId] : []);
    if (!missing.length) return;
    indexing = true;
    void Promise.allSettled(missing.map(id => refreshRoom(id))).finally(() => indexing = false);
  }
  function activate(item: PaletteItem | undefined) {
    if (!item) return;
    query = '';
    choice = undefined;
    if (item.action) { closeDialogsOnNavigation(); item.action(); return; }
    if (item.dialog) { openDialog(item.dialog); return; }
    if (item.goTo) { closeDialogsOnNavigation(); go(item.goTo, item.conversationId); }
  }
  function navigatePalette(e: KeyboardEvent) {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (matches.length) choice = choice === undefined ? (e.key === 'ArrowDown' ? 0 : matches.length - 1) :
        (choice + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length;
    }
    if (e.key === 'Enter') { e.preventDefault(); activate(matches[choice ?? 0]); }
  }
  function addDraft(text: string, target = activeTarget) {
    if (text) drafts.update(old => ({...old,[target]: (old[target] ? old[target] + '\n' : '') + text}));
    jumpToPhoneDraft(target);
  }
  async function copyText() {
    if (!excerpt) return;
    try { await navigator.clipboard.writeText(excerpt.markdown); copyStatus = $live ? 'Copied message text.' : 'Copied fixture text.'; }
    catch { copyStatus = 'Clipboard unavailable. Select the text to copy it.'; }
  }
</script>

<Dialog id="palette" title="Command palette">
  <label>{$live ? 'Jump to a project, task or screen' : 'Find a screen or dialog'}
    <!-- svelte-ignore a11y_autofocus (A deliberate modal keyboard action moves focus to its search field.) -->
    <input type="search" placeholder={$live ? 'Type a project, task or screen' : 'Try diff, Today or Scratch'} value={query} autofocus
      aria-controls="palette-matches" onfocus={loadPaletteTasks} oninput={e => { query = e.currentTarget.value; choice = undefined; }} onkeydown={navigatePalette}/>
  </label>
  <div class="spread">
    {#if $live}<span></span>{:else}<p class="meta">Scope: {projectTitle}</p>{/if}
    <p class="palette-keys meta">
      <span><kbd aria-label="Up arrow">↑</kbd> <kbd aria-label="Down arrow">↓</kbd> Move</span>
      <span><kbd aria-label="Return">↵</kbd> Open</span>
      <span><kbd aria-label="Escape"><span class="sr-only" aria-hidden="true">⎋</span><Icon name="escape"/></kbd> Close</span>
    </p>
  </div>
  <ul class="list" id="palette-matches">
    {#each matches as item,index (item.key)}
      <li><button class="attention" class:palette-choice={index === choice} type="button" onclick={() => activate(item)}>
        <span class="headline">{item.title}</span><span class="meta">{item.description}</span>
      </button></li>
    {:else}<li><p class="meta">No matching commands. Try a different term or clear the filter.</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="search" title="Search conversations" phone>
  <!-- svelte-ignore a11y_autofocus (Opening search moves focus to its field so the first keystroke counts.) -->
  <label><span class="sr-only">Search term</span><input type="search" placeholder="Word or phrase" bind:value={search} autofocus onfocus={loadIndex}></label>
  {#if searchError}
    <p class="meta" role="status">{searchError}</p>
  {:else if search.trim()}
    <p class="meta" role="status">
      {#if $live && [...search.trim()].length < 2}
        Type at least 2 characters to search.
      {:else if searching}
        Searching recent chats
      {:else}
        {countLabel(displayHits.length, $live ? 'match' : 'example match', $live ? 'matches' : 'example matches')}{#if $live && searchMode === 'offline'}{' '}(offline: loaded chats only){:else if $live && serverPartial}{' '}(partial results, time limit reached){/if}
      {/if}
    </p>
  {/if}
  <ul class="list">
    {#each displayHits as hit (hit.conversationId + ':' + hit.messageId)}
      {@const term = search.trim()}
      <li><a class="attention" href={href('chat', hit.conversationId, hit.messageId)} onclick={dismiss}>
        {#if hit.heading}<span class="headline truncate">{#each highlightParts(hit.heading, term) as part}{#if part.hit}<mark class="search-hit">{part.text}</mark>{:else}{part.text}{/if}{/each}</span>{/if}
        <span class="clamp-3 body-sm">{#each highlightParts(hit.snippet, term) as part}{#if part.hit}<mark class="search-hit">{part.text}</mark>{:else}{part.text}{/if}{/each}</span>
        <span class="meta spread"><span>{hit.label}</span><time datetime={hit.at}>{searchTimeLabel(hit.at, snapshot.observedAt)}</time></span>
      </a></li>
    {:else}<li><p class="meta">{searchError ? '' : search.trim() ? ($live && [...search.trim()].length < 2 ? 'Enter 2 or more characters to search projects and tasks.' : searching ? 'Searching recent project and task chats' : searchMode === 'offline' ? 'Offline: no matches in chats already loaded on this device.' : 'No matching turns in recent project chats or open and closed tasks.') : $live ? 'Searches the recent tail of every project chat and open or closed task on this host. Older history beyond the recent log tail is not searched.' : 'Searches the chats opened on this device.'}</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="project-sheet" title={projectTitle} phone>
  {#if project}
  <div class="spread mb-2">
    <p class="meta">{project.openTasks} of {countLabel(project.taskLimit, 'task slot')} used</p>
    {#if $live && project.project.conversationId}
      <a class="btn quiet sm xs" href={href('chat', project.project.conversationId)} onclick={dismiss}>Project chat</a>
    {/if}
  </div>
  <ul class="list">
    <li class="card">
      <div class="spread"><h3>Tasks</h3>{#if !$live}<a class="btn sm" href={href('board')} onclick={dismiss}>Open board</a>{/if}</div>
      {#if $live}
        <div class="stack-xs mt-1">
          {#each project.tasks.filter(t => t.column !== 'closed') as task (task.id)}
            <a class="attention" href={href('chat', task.conversationId)} onclick={dismiss}>
              <span class="spread"><span class="headline">{task.title}</span><span class={'status ' + statusClass[task.status]}>{statusLabel[task.status]}</span></span>
              <span class="meta mono">{task.id}</span>
            </a>
          {:else}<p class="meta">No open tasks in this project.</p>{/each}
          {#if project.tasks.some(t => t.column === 'closed')}
            <details class="mt-1">
              <summary class="meta">{countLabel(project.tasks.filter(t => t.column === 'closed').length, 'closed task')}</summary>
              <div class="stack-xs mt-1">
                {#each project.tasks.filter(t => t.column === 'closed').slice(0, 10) as task (task.id)}
                  <a class="meta closed-task" href={href('chat', task.conversationId)} onclick={dismiss}>{#if task.title !== task.id}<span class="truncate" title={task.title}>{task.title}</span>{/if}<span class="mono">{task.id}</span></a>
                {/each}
              </div>
            </details>
          {/if}
        </div>
      {:else}
        {#each project.tasks as task (task.id)}<p class="meta spread"><span>{task.title}</span><span>{task.summary}</span></p>{:else}<p class="meta">No tasks in this project.</p>{/each}
      {/if}
    </li>
    <li class="card"><h3>Requests and folds</h3>
      {#each project.requests.slice(0, 8) as request (request.id)}
        <p class="meta spread"><span class="truncate" title={plainText(request.summary)}>{request.title}, {request.kind} {request.status}</span><time datetime={request.at}>{dayTimeLabel(request.at, snapshot.observedAt)}</time></p>
      {:else}<p class="meta">No requests or folds.</p>{/each}
    </li>
    <li class="card"><h3>Notes</h3>
      {#each project.notes as note (note.id)}<details><summary>{note.title}</summary><div class="note-preview body-sm"><Markdown text={note.markdown}/></div></details>{:else}<p class="meta">No notes in this project.</p>{/each}
    </li>
    {#if project.schedules.length}
      <li class="card"><h3>Schedules</h3>
        {#each project.schedules as sched (sched.id)}<p class="meta spread"><span>{sched.title}</span><time datetime={sched.at}>{timeLabel(sched.at)}</time></p>{/each}
      </li>
    {/if}
    {#if !$live || project.diffs[0]}
      <li class="card"><div class="spread"><h3>Repository and diff</h3>{#if project.diffs[0]}<a class="btn sm" href={href('review', $focus.main, project.diffs[0].id)} onclick={dismiss}>See diff</a>{/if}</div>
        {#if project.diffs[0]}<p class="meta"><code>{project.diffs[0].repo.branch}</code></p><p class="meta">{project.diffs[0].repo.summary}</p>{:else}<p class="meta">No diff was captured for this project.</p>{/if}
      </li>
    {/if}
  </ul>
  {:else}<p class="meta">Loading project details</p>{/if}
</Dialog>

<Dialog id="slash" title="Slash commands" phone>
  <p class="meta">Commands for {task?.page.title ?? 'task chat'}. No command sends automatically.</p>
  <ul class="list">
    <li><a class="attention" href={href('review')} onclick={dismiss}><span class="headline">/diff</span><span class="meta">Open the evidence beside chat</span></a></li>
    <li><a class="attention" href={href('board')} onclick={dismiss}><span class="headline">/board</span><span class="meta">Open {projectTitle} tasks</span></a></li>
    <li><button class="attention" type="button" onclick={() => addDraft('Could you include what passed and what remains unverified?')}><span class="headline">/review</span><span class="meta">Insert a review template into the draft</span></button></li>
  </ul>
</Dialog>

<Dialog id="mentions" title="Mention" phone>
  <label>Filter references<input type="search" bind:value={mention}></label>
  <p class="meta">Insert a reference. File contents are not copied.</p>
  <ul class="list">
    {#each (project?.files ?? []).filter(file => file.path.toLowerCase().includes(mention.toLowerCase())) as file (file.id)}
      <li><button class="attention" type="button" onclick={() => addDraft('@' + file.path)}><span class="headline">{file.path}</span><span class="meta">{projectTitle}</span></button></li>
    {:else}<li><p class="meta">No matching references.</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="attachments" title="Attachments" phone>
  <p class="muted body-sm">Attachments aren’t available in this mode.</p>
  <p class="meta rule mt-3">No picker, upload or local file access.</p>
</Dialog>

<Dialog id="actions" title="Message actions" phone>
  <p class="meta">No action sends a message.</p>
  <ul class="list">
    <li><button class="attention" type="button" onclick={copyText} disabled={!excerpt?.markdown}><span class="headline">Copy plain text</span><span class="meta">{$live ? 'Copy this turn' : 'Copy this fixture turn'}</span></button></li>
    <li><button class="attention" type="button" onclick={() => excerpt && addDraft('> ' + excerpt.markdown, $messageActions?.conversationId)} disabled={!excerpt?.markdown}><span class="headline">Quote in draft</span><span class="meta">Nothing sends automatically</span></button></li>
  </ul>
  {#if copyStatus}<p class="receipt mt-2" role="status">{copyStatus}</p>{/if}
</Dialog>

<!-- The dialogs below are fixture previews of later phases. Live mode has none of them. -->
{#if !$live}
<Dialog id="reply" title="Reply with context" phone>
  <p class="meta mb-2">To: Terminal preview / turn 12</p>
  <label>Your answer<textarea placeholder="Explain what should ship first" bind:value={replyDraft}></textarea></label>
  <button class="btn primary" type="button" onclick={() => replyShown = true}>Queue answer</button>
  {#if replyShown}<p class="receipt mt-2" role="status">Fixture only. Nothing was delivered.</p>{/if}
</Dialog>

<Dialog id="blocker" title="iOS build" phone>
  {#if blocker}
    <div class="spread"><span class="status block">{blocker.label}</span><time class="meta mono" datetime={blocker.at}>{timeLabel(blocker.at)}</time></div>
    <p class="rule mt-3 body-sm">The build worker is offline. The queue will pick up when the Mac reconnects.</p>
    <p class="meta mt-2">Source: {blocker.subtitle}</p>
    <div class="row dialog-actions"><a class="btn sm" href={href('chat',blocker.conversationId,blocker.messageId)} onclick={dismiss}>Open source turn</a></div>
  {/if}
</Dialog>

<Dialog id="capture" title="Quick capture" phone>
  <p class="meta mb-3">Destination: Scratch. The current chat is not copied.</p>
  <label>Title<input type="text" placeholder="Give the idea a name" value={$captureDraft.title} oninput={e => {
    const title = e.currentTarget.value; captureDraft.update(old => ({...old,title})); captureShown = false;
  }}></label>
  <label>Brief<textarea placeholder="Context and done check" value={$captureDraft.brief} oninput={e => {
    const brief = e.currentTarget.value; captureDraft.update(old => ({...old,brief})); captureShown = false;
  }}></textarea></label>
  <button class="btn primary" type="button" onclick={() => captureShown = true}>Preview scratch task</button>
  {#if captureShown}<p class="receipt mt-2" role="status">Fixture draft only. No task created.</p>{/if}
</Dialog>

<Dialog id="pair" title="Pair this device" phone>
  <p class="muted body-sm mb-3">A later phase connects to your private workspace with a single-use code that expires in ten minutes. No pairing is available in this preview.</p>
  <label>Pairing code<input type="text" disabled placeholder="Not available in fixture mode"></label>
  <p class="meta">Example access: read only for 30 days. Chat, task and terminal grants are separate.</p>
  <div class="row dialog-actions">
    <button class="btn sm" type="button" onclick={() => devicePreview = 'offline'}>Preview offline state</button>
    <button class="btn sm" type="button" onclick={() => devicePreview = 'expired'}>Preview expired code</button>
  </div>
  {#if devicePreview}<p class="receipt mt-2" role="status">{devicePreview === 'offline' ? 'Fixture offline. Last observed ' + timeLabel(snapshot.observedAt) + '. Reading is available. Sending is off.' : 'Fixture code expired. Request a new code from the CLI in a later phase.'}</p>{/if}
</Dialog>

<Dialog id="notifications" title="Notifications">
  <p class="meta">{snapshot.notifications.length}&nbsp;unread. Snoozing does not clear Needs you.</p>
  <ul class="list">
    {#each snapshot.notifications as item (item.id)}
      <li class="card">
        <div class="spread"><h3>{item.kind === 'decision' ? 'Snapshot decision' : item.title}</h3><span class="status wait">Unread</span></div>
        <p class="meta spread"><span>{item.subtitle}</span><time datetime={item.at}>{timeLabel(item.at)}</time></p>
        <div class="row mt-1">
          <button class="btn sm" type="button" onclick={() => {
            if (item.kind === 'decision' && ['review','parallel','board','focus'].includes($route.view)) {
              dismiss(); go('parallel',item.conversationId,item.messageId);
            } else openSource(item);
          }}>Open source</button>
          {#if item.kind === 'decision'}<button class="btn quiet sm" type="button" onclick={() => snoozed = true}>Snooze to {snapshot.today.upcoming[1] ? timeLabel(snapshot.today.upcoming[1].at) : 'later'}</button>{/if}
        </div>
        {#if item.kind === 'decision' && snoozed}<p class="receipt" role="status">Fixture snoozed. The decision stays in Needs you.</p>{/if}
      </li>
    {:else}<li><p class="meta">No unread notifications.</p></li>{/each}
  </ul>
</Dialog>
{/if}

<!-- Live mode shows usage as a page and the model as a read only label. These two stay fixture previews. -->
{#if !$live}
<Dialog id="health" title="Usage and session health" phone>
  {#if usage}
    <div class="stack">
      <div class="card">
        <div class="spread"><h3>{projectTitle}</h3>{#if usage.rotationDue}<span class="status wait">Rotation due</span>{/if}</div>
        <p class="muted body-xs spread"><span>Generation {usage.generation}</span>{#if usage.contextPercent !== undefined}<span>Context {percentLabel(usage.contextPercent)}</span>{/if}</p>
        {#if usage.contextPercent !== undefined}<progress class="fixture-meter warn" value={usage.contextPercent} max="100" aria-label="Context used"></progress>{/if}
        <p class="meta">Observed at {timeLabel(usage.observedAt)}. Task sessions do not rotate.</p>
      </div>
      {#each subscriptions as [name, pools] (name)}
        {@const stale = pools.find(pool => pool.stale)}
        <div class="card usage-card">
          <div class="spread">
            <h3>{name}</h3>
            {#if stale}<span class="status wait">Stale, updated {ageLabel(stale.observedAt ?? '', usage.observedAt)}</span>{/if}
          </div>
          {#each pools as pool (pool.window)}
            <div class="usage-window">
              <p class="spread"><span class="body-sm">{windowLabel(pool.window)}</span><span class="body-sm">{percentLabel(pool.usedPercent)}</span></p>
              <progress class="fixture-meter" value={pool.usedPercent} max="100" aria-label={name + ', ' + windowLabel(pool.window) + ' usage'}></progress>
              <p class="meta">{pool.resetsAt ? 'Resets ' + dayTimeLabel(pool.resetsAt, snapshot.observedAt) : 'No reset time reported'}</p>
            </div>
          {/each}
        </div>
      {:else}<p class="meta">No shared pool usage was reported.</p>{/each}
    </div>
  {:else}<p class="meta">No usage was reported for this project.</p>{/if}
</Dialog>

<Dialog id="mac-model" title="Model">
  <p class="body-sm"><strong>{initialModel ?? 'Unknown'}</strong> is the current model for {projectTitle}.</p>
  <p class="meta mt-1">Model switching uses the next idle turn and is planned for later.</p>
  <ul class="list">
    {#if initialModel}<li class="card spread"><span>{initialModel}</span><span class="status pass">Active</span></li>
    {:else}<li><p class="meta">No active model was reported.</p></li>{/if}
    <li class="card spread"><span>DeepSeek Flash</span><span class="count">Later</span></li>
  </ul>
</Dialog>
{/if}

{#if !$live}
<Dialog id="lease" title="Terminal control preview">
  <p class="meta mb-3">Session {project?.terminal?.sessionId}</p>
  <div class="card"><h3>Viewing is not controlling</h3><p class="body-sm muted">In a later phase, a separate grant would allow input to this session for a short time. The chat composer would pause while that grant is active.</p></div>
  <p class="meta rule mt-3">This preview does not connect to Rex or accept terminal input.</p>
</Dialog>
{/if}

<Dialog id="receipts" title={$live ? 'Delivery receipts' : 'Fixture delivery receipts'} phone>
  {#if !$live}<p class="meta">Synthetic delivery history. This preview cannot send anything.</p>{/if}
  <ul class="list">
    {#each receipts as receipt (receipt.id)}
      <li class="card">
        <div class="spread"><span class:wait={receipt.status === 'queued'} class:pass={receipt.status === 'observed' || receipt.status === 'delivered'} class:block={receipt.status === 'failed' || receipt.status === 'uncertain'} class="status capitalize">{receipt.status}</span>{#if receipt.at}<time class="meta mono" datetime={receipt.at}>{timeLabel(receipt.at)}</time>{/if}</div>
        <p class="meta">{receipt.label}</p>
        {#if receipt.messageId}<a class="btn sm" href={href('chat',activeTarget,receipt.messageId)} onclick={dismiss}>Open observed turn</a>{/if}
      </li>
    {:else}<li><p class="meta">No delivery receipts for this conversation.</p></li>{/each}
  </ul>
</Dialog>
