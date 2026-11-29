<script lang="ts">
  import { refreshProject, rooms } from './api';
  import Composer from './Composer.svelte';
  import Message from './Message.svelte';
  import Icon from './Icon.svelte';
  import { href, openDialog, timeLabel, statusClass, statusLabel } from './state';
  import type { Terminal } from './types';

  let { terminal, projectId }: { terminal: Terminal; projectId: string } = $props();
  let room = $derived($rooms[terminal.conversationId]);
  let reloadState = $state<'ready' | 'loading' | 'reloaded' | 'failed'>('ready');

  async function reloadSnapshot() {
    reloadState = 'loading';
    try { await refreshProject(projectId); reloadState = 'reloaded'; }
    catch { reloadState = 'failed'; }
  }
</script>

<main class="work-stage">
  <div class="work">
    <aside class="rail" aria-label="Terminal navigation">
      <nav aria-label="Terminal views">
        <a class="navitem" href={href('review')}><span><Icon name="back"/> Back to review</span></a>
        <a class="navitem" href={href('chat', terminal.conversationId)}>Task on phone</a>
        <a class="navitem" href={href('terminal')} aria-current="page"><span>{room?.page.title ?? 'Terminal preview'}</span><span class="rail-dot working" aria-label="Working"></span></a>
      </nav>
      <div class="foot">
        <div class="card surface"><p class="label-strong">Snapshot only</p><p class="meta">No live Rex connection or terminal input.</p></div>
      </div>
    </aside>
    <section class="workspace-pane" aria-labelledby="terminal-chat-title">
      <header class="top">
        <div class="top-title"><h1 id="terminal-chat-title" title={room?.page.title ?? 'Terminal preview'}>{room?.page.title ?? 'Terminal preview'}</h1><span class="meta mono">{terminal.sessionId}</span></div>
        <div class="row row-tight">
          {#if room}<span class={'status ' + statusClass[room.page.status]}>{statusLabel[room.page.status]}</span>{/if}
          <button type="button" class="btn quiet sm narrow-only" onclick={() => {
            document.getElementById('terminal-context')?.scrollIntoView({ block: 'start' });
          }}>Snapshot</button>
        </div>
      </header>
      <div class="pane-scroll turns">
        {#each room?.items.filter(message => message.surface === 'terminal') ?? [] as message (message.id)}
          <Message {message} surface="terminal" conversationId={terminal.conversationId}/>
        {:else}<p class="meta">No chat turns accompany this snapshot.</p>{/each}
      </div>
      <Composer id={terminal.conversationId} title={room?.page.title ?? 'Terminal preview'} mode="terminal" session={terminal.sessionId}/>
    </section>
    <section class="context" id="terminal-context" aria-label="Snapshot pane">
      <header class="top">
        <div class="top-title"><h2>Rex snapshot</h2><span class="meta mono">{terminal.sessionId}</span></div>
        <span class="status">Input off</span>
      </header>
      <div class="context-body stack">
        <div class="spread">
          <p class="meta">Captured {timeLabel(terminal.capturedAt)}</p>
          <button class="btn sm" type="button" disabled={reloadState === 'loading'} onclick={reloadSnapshot}>{reloadState === 'loading' ? 'Refreshing' : reloadState === 'failed' ? 'Retry snapshot' : 'Refresh snapshot'}</button>
        </div>
        {#if reloadState === 'reloaded'}<p class="receipt" role="status">Fixture snapshot reloaded. No live connection was opened.</p>
        {:else if reloadState === 'failed'}<p class="receipt" role="status"><strong>Stale source</strong>: The fixture source is unreachable. Showing the last loaded snapshot.</p>{/if}
        {#if terminal.lines.length}
        <div class="term-window">
          <div class="term-bar">
            <span class="term-dots" aria-hidden="true"><span></span><span></span><span></span></span>
            <span>Read-only snapshot</span>
          </div>
          <div class="term-body">
            <!-- svelte-ignore a11y_no_noninteractive_tabindex (Scrollable output must be keyboard reachable.) -->
            <pre tabindex="0" aria-label="Captured output">{#each terminal.lines as line}{#if line.kind === 'prompt'}<span class="term-prompt">{line.text.slice(0, 1)}</span>{line.text.slice(1)}{:else if line.kind === 'pass'}{@const firstSpace = line.text.indexOf(' ')}<span class="term-ok">{line.text.slice(0,firstSpace)}</span>{line.text.slice(firstSpace)}{:else}<span class:term-muted={line.kind === 'muted'}>{line.text}</span>{/if}{'\n'}{/each}</pre>
          </div>
        </div>
        {:else}<p class="meta">No terminal output was captured.</p>{/if}
        <div class="card surface">
          <h3>Viewing, not controlling</h3>
          <p class="muted body-sm">This preview only shows captured output. Live view and input would require separate grants.</p>
          <button class="btn sm mt-2" type="button" onclick={() => openDialog('lease')}>See later control design</button>
        </div>
      </div>
    </section>
  </div>
</main>
