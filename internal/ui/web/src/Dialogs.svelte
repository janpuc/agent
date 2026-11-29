<script lang="ts">
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import { focus, live, rooms } from './api';
  import { captureDraft, countLabel, dismiss, drafts, go, href, jumpToPhoneDraft, messageActions, openDialog, openSource, percentLabel, dayTimeLabel, route, theme, timeLabel } from './state';
  import type { ProjectDetail, Snapshot } from './types';
  import type { View } from './state';
  let { snapshot, project }: { snapshot: Snapshot; project: ProjectDetail } = $props();
  let captureShown = $state(false);
  let replyShown = $state(false);
  let replyDraft = $state('');
  let devicePreview = $state<'offline' | 'expired'>();
  let snoozed = $state(false);
  let query = $state('');
  let search = $state('snapshot');
  let mention = $state('snap');
  let choice = $state<number>();
  let copyStatus = $state('');
  let task = $derived($rooms[$focus.task]);
  let blocker = $derived(snapshot.attention.find(item => item.kind === 'blocker'));
  let activeTarget = $derived($route.conversationId ?? $focus.task);
  let excerpt = $derived($messageActions?.message);
  $effect(() => { if ($messageActions) copyStatus = ''; });
  let usage = $derived(project.usage);
  let receipts = $derived($rooms[activeTarget]?.page.receipts ?? []);
  let initialModel = $derived($rooms[$focus.main]?.page.model);
  const commands: {title: string; description: string; goTo?: View; dialog?: string}[] = [
    {title:'Open task beside chat',description:'Terminal preview',goTo:'parallel'},
    {title:'Show latest diff',description:'Workbench turn 11',goTo:'review'},
    {title:'Go to Today',description:'Across all projects',goTo:'today'},
    {title:'New scratch task',description:'Save an idea in Scratch',dialog:'capture'},
    {title:'Go to Needs you',description:'Open blockers and decisions',goTo:'needs'},
    {title:'Open projects',description:'Across all projects',goTo:'projects'},
    {title:'Show task board',description:'Review Workbench tasks and requests',goTo:'board'},
    {title:'Focus on chat',description:'Hide the second pane',goTo:'focus'},
    {title:'Show terminal snapshot',description:'Captured output only',goTo:'terminal'},
    {title:'Search conversations',description:'Find turns in the loaded index',dialog:'search'},
    {title:'Notifications',description:'Review unread items',dialog:'notifications'},
    {title:'Appearance',description:'Choose how the cockpit looks',dialog:'appearance'},
    {title:'Usage and session health',description:'Workbench usage and health',dialog:'health'},
    {title:'Device pairing preview',description:'See how pairing works',dialog:'pair'}
  ];
  // Live mode is read only and has no fixture turns, so its palette drops capture and names the
  // project in focus instead of the fixture's examples.
  let available = $derived($live ? commands.filter(item => item.dialog !== 'capture').map(item => ({ ...item, description: liveDescription(item) })) : commands);
  function liveDescription(item: typeof commands[number]) {
    const name = project.project.title;
    switch (item.goTo ?? item.dialog) {
      case 'parallel': return 'Task and chat side by side';
      case 'review': return 'Latest diff in ' + name;
      case 'board': return 'Review ' + name + ' tasks';
      case 'health': return name + ' usage and health';
      case 'pair': return 'This device and its pairing';
      default: return item.description;
    }
  }
  let matches = $derived(query.trim() ? available.filter(item => (item.title + ' ' + item.description).toLowerCase().includes(query.trim().toLowerCase())) : available.slice(0, 4));
  let found = $derived(Object.values($rooms).flatMap(({page,items}) => items.filter(message => {
    if (message.surface || !search.trim()) return false;
    return (message.heading ?? message.decision?.title ?? message.markdown).toLowerCase().includes(search.trim().toLowerCase());
  }).map(message => ({ page, message })))
    .sort((a, b) => b.message.at.localeCompare(a.message.at) || a.page.id.localeCompare(b.page.id) || a.message.id.localeCompare(b.message.id))
    .slice(0, 12));

  function activate(item: typeof commands[number] | undefined) {
    if (!item) return;
    if (item.dialog) { openDialog(item.dialog); return; }
    if (item.goTo) { dismiss(); go(item.goTo); }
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
    try { await navigator.clipboard.writeText(excerpt.markdown); copyStatus = 'Copied fixture text.'; }
    catch { copyStatus = 'Clipboard unavailable. Select the text to copy it.'; }
  }
</script>

<Dialog id="palette" title="Command palette">
  <label>Find an action, task or project
    <!-- svelte-ignore a11y_autofocus (A deliberate modal keyboard action moves focus to its search field.) -->
    <input type="search" placeholder="Try diff, Today or Scratch" value={query} autofocus
      aria-controls="palette-matches" oninput={e => { query = e.currentTarget.value; choice = undefined; }} onkeydown={navigatePalette}/>
  </label>
  <div class="spread">
    <p class="meta">Scope: {project.project.title}</p>
    <p class="palette-keys meta">
      <span><kbd aria-label="Up arrow">↑</kbd> <kbd aria-label="Down arrow">↓</kbd> Move</span>
      <span><kbd aria-label="Return">↵</kbd> Open</span>
      <span><kbd aria-label="Escape"><span class="sr-only" aria-hidden="true">⎋</span><Icon name="escape"/></kbd> Close</span>
    </p>
  </div>
  <ul class="list" id="palette-matches">
    {#each matches as item,index (item.title)}
      <li><button class="attention" class:palette-choice={index === choice} type="button" onclick={() => activate(item)}>
        <span class="headline">{item.title}</span><span class="meta">{item.description}</span>
      </button></li>
    {:else}<li><p class="meta">No matching commands. Try a project name or clear the filter.</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="search" title="Search conversations" phone>
  <label>Search {$live ? 'loaded' : 'fixture'} conversations<input type="search" bind:value={search}></label>
  <p class="meta">{countLabel(found.length, 'example match', 'example matches')} in the loaded index</p>
  <ul class="list">
    {#each found as {page,message} (page.id + message.id)}
      {@const heading = message.heading || message.decision?.title || message.markdown}
      <li><a class="attention" href={href('chat',page.id,message.id)} onclick={dismiss}>
        <span class="headline truncate" title={heading}>{heading}</span>
        <span class="meta spread"><span>{page.title}</span><time datetime={message.at}>{timeLabel(message.at)}</time></span>
      </a></li>
    {:else}<li><p class="meta">{search.trim() ? 'No matching turns. Try a different term.' : 'Enter a term to search the loaded conversations.'}</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="project-sheet" title={project.project.title} phone>
  <p class="meta">{project.openTasks} of {countLabel(project.taskLimit, 'task slot')} used</p>
  <ul class="list">
    <li class="card"><div class="spread"><h3>Tasks</h3><a class="btn sm" href={href('board')} onclick={dismiss}>Open board</a></div>
      {#each project.tasks as task (task.id)}<p class="meta spread"><span>{task.title}</span><span>{task.summary}</span></p>{:else}<p class="meta">No tasks in this project.</p>{/each}
    </li>
    <li class="card"><h3>Requests &amp; folds</h3>
      {#each project.requests as request (request.id)}<p class="meta spread"><span>{request.title}</span><span>{request.kind} / {request.status}</span></p>{:else}<p class="meta">No requests or folds.</p>{/each}
    </li>
    <li class="card"><h3>Notes</h3>
      {#each project.notes as note (note.id)}<details><summary>{note.title}</summary><p class="meta">{note.markdown}</p></details>{:else}<p class="meta">No notes in this project.</p>{/each}
    </li>
    <li class="card"><div class="spread"><h3>Repository &amp; diff</h3>{#if project.diffs[0]}<a class="btn sm" href={href('review', $focus.main, project.diffs[0].id)} onclick={dismiss}>See diff</a>{/if}</div>
      {#if project.diffs[0]}<p class="meta"><code>{project.diffs[0].repo.branch}</code></p><p class="meta">{project.diffs[0].repo.summary}</p>{:else}<p class="meta">No diff was captured for this project.</p>{/if}
    </li>
  </ul>
</Dialog>

<Dialog id="slash" title="Slash commands" phone>
  <p class="meta">Commands for {task?.page.title ?? 'task chat'}. No command sends automatically.</p>
  <ul class="list">
    <li><a class="attention" href={href('review')} onclick={dismiss}><span class="headline">/diff</span><span class="meta">Open the evidence beside chat</span></a></li>
    <li><a class="attention" href={href('board')} onclick={dismiss}><span class="headline">/board</span><span class="meta">Open Workbench tasks</span></a></li>
    <li><button class="attention" type="button" onclick={() => addDraft('Could you include what passed and what remains unverified?')}><span class="headline">/review</span><span class="meta">Insert a review template into the draft</span></button></li>
  </ul>
</Dialog>

<Dialog id="mentions" title="Mention" phone>
  <label>Filter references<input type="search" bind:value={mention}></label>
  <p class="meta">Insert a fixture reference. File contents are not copied.</p>
  <ul class="list">
    {#each project.files.filter(file => file.path.toLowerCase().includes(mention.toLowerCase())) as file (file.id)}
      <li><button class="attention" type="button" onclick={() => addDraft('@' + file.path)}><span class="headline">{file.path}</span><span class="meta">Workbench, fixture file</span></button></li>
    {:else}<li><p class="meta">No matching references.</p></li>{/each}
  </ul>
</Dialog>

<Dialog id="attachments" title="Attachments" phone>
  <p class="muted body-sm">Attachments aren’t available in fixture mode.</p>
  <p class="meta rule mt-3">Preview only. No picker, upload or local file access.</p>
</Dialog>

<Dialog id="actions" title="Message actions" phone>
  <p class="meta">No action sends a message.</p>
  <ul class="list">
    <li><button class="attention" type="button" onclick={copyText} disabled={!excerpt?.markdown}><span class="headline">Copy plain text</span><span class="meta">Copy this fixture turn</span></button></li>
    <li><button class="attention" type="button" onclick={() => excerpt && addDraft('> ' + excerpt.markdown, $messageActions?.conversationId)} disabled={!excerpt?.markdown}><span class="headline">Quote in draft</span><span class="meta">Nothing sends automatically</span></button></li>
  </ul>
  {#if copyStatus}<p class="receipt mt-2" role="status">{copyStatus}</p>{/if}
</Dialog>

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

<Dialog id="appearance" title="Appearance" phone>
  <p class="meta">Only the theme preference is saved by this dialog.</p>
  <div class="segmented mt-3" role="group" aria-label="Theme">
    {#each ['system','light','dark'] as const as choice (choice)}
      <button class="seg-btn capitalize" aria-pressed={$theme === choice} type="button" onclick={() => theme.set(choice)}>{choice}</button>
    {/each}
  </div>
</Dialog>

<Dialog id="pair" title={$live ? 'This device' : 'Pair this device'} phone>
  {#if $live}
  <p class="muted body-sm mb-3">This browser is paired read only for 30 days. Chat, task and terminal grants are separate.</p>
  <p class="meta">To remove it, run <code>agent ui devices</code> and <code>agent ui revoke</code> on the host. This page returns to pairing on its next read.</p>
  {:else}
  <p class="muted body-sm mb-3">A later phase connects to your private workspace with a single-use code that expires in ten minutes. No pairing is available in this preview.</p>
  <label>Pairing code<input type="text" disabled placeholder="Not available in fixture mode"></label>
  <p class="meta">Example access: read only for 30 days. Chat, task and terminal grants are separate.</p>
  <div class="row dialog-actions">
    <button class="btn sm" type="button" onclick={() => devicePreview = 'offline'}>Preview offline state</button>
    <button class="btn sm" type="button" onclick={() => devicePreview = 'expired'}>Preview expired code</button>
  </div>
  {#if devicePreview}<p class="receipt mt-2" role="status">{devicePreview === 'offline' ? 'Fixture offline. Last observed ' + timeLabel(snapshot.observedAt) + '. Reading is available. Sending is off.' : 'Fixture code expired. Request a new code from the CLI in a later phase.'}</p>{/if}
  {/if}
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

<Dialog id="health" title="Usage &amp; session health">
  {#if usage}
    <div class="stack">
      <div class="card">
        <div class="spread"><h3>{project.project.title}</h3>{#if usage.rotationDue}<span class="status wait">Rotation due</span>{/if}</div>
        <p class="muted body-xs spread"><span>Generation {usage.generation}</span>{#if usage.contextPercent !== undefined}<span>Context {percentLabel(usage.contextPercent)}</span>{/if}</p>
        {#if usage.contextPercent !== undefined}<progress class="fixture-meter warn" value={usage.contextPercent} max="100" aria-label="Context used"></progress>{/if}
        <p class="meta">Observed at {timeLabel(usage.observedAt)}. Task sessions do not rotate.</p>
      </div>
      {#each usage.pools as pool (pool.name + pool.window)}
        <div class="card usage-row">
          <div class="spread"><h3>Shared {pool.name} pool</h3><span class="meta mono">{percentLabel(pool.usedPercent)}</span></div>
          <progress class="fixture-meter" value={pool.usedPercent} max="100" aria-label={pool.name + ' usage'}></progress>
          <p class="meta spread"><span>{pool.window}</span><span>Resets {dayTimeLabel(pool.resetsAt, snapshot.observedAt)}</span></p>
        </div>
      {:else}<p class="meta">No shared pool usage was reported.</p>{/each}
    </div>
  {:else}<p class="meta">No usage was reported for this project.</p>{/if}
</Dialog>

<Dialog id="mac-model" title="Model">
  <p class="body-sm"><strong>{initialModel ?? 'Unknown'}</strong> is the current model for {project.project.title}.</p>
  <p class="meta mt-1">Model switching uses the next idle turn and is planned for later.</p>
  <ul class="list">
    {#if initialModel}<li class="card spread"><span>{initialModel}</span><span class="status pass">Active</span></li>
    {:else}<li><p class="meta">No active model was reported.</p></li>{/if}
    <li class="card spread"><span>DeepSeek Flash</span><span class="count">Later</span></li>
  </ul>
</Dialog>

<Dialog id="lease" title="Terminal control preview">
  <p class="meta mb-3">Session {project.terminal?.sessionId}</p>
  <div class="card"><h3>Viewing is not controlling</h3><p class="body-sm muted">In a later phase, a separate grant would allow input to this session for a short time. The chat composer would pause while that grant is active.</p></div>
  <p class="meta rule mt-3">This preview does not connect to Rex or accept terminal input.</p>
</Dialog>

<Dialog id="receipts" title="Fixture delivery receipts" phone>
  <p class="meta">Synthetic delivery history. This preview cannot send anything.</p>
  <ul class="list">
    {#each receipts as receipt (receipt.id)}
      <li class="card">
        <div class="spread"><span class:wait={receipt.status === 'queued'} class:pass={receipt.status === 'observed'} class="status capitalize">{receipt.status}</span><time class="meta mono" datetime={receipt.at}>{timeLabel(receipt.at)}</time></div>
        <p class="meta">{receipt.label}</p>
        {#if receipt.messageId}<a class="btn sm" href={href('chat',activeTarget,receipt.messageId)} onclick={dismiss}>Open observed turn</a>{/if}
      </li>
    {:else}<li><p class="meta">No delivery receipts for this conversation.</p></li>{/each}
  </ul>
</Dialog>
