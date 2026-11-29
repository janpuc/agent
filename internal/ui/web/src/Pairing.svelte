<script lang="ts">
  import { pairDevice, revoked } from './api';
  import Mark from './Mark.svelte';

  let code = $state('');
  let error = $state('');
  let busy = $state(false);
  let parts = $derived(code.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 8));

  async function submit(e: Event) {
    e.preventDefault();
    if (parts.length !== 8) return;
    busy = true;
    error = '';
    try {
      const ok = await pairDevice(parts.slice(0, 4) + '-' + parts.slice(4, 8));
      if (!ok) error = 'Invalid or expired code.';
    } catch {
      error = 'Could not reach the cockpit.';
    } finally {
      busy = false;
    }
  }
</script>

<main class="pairing-screen">
  <div class="pairing-card">
    <Mark size={36}/>
    <h1>Pair this device</h1>
    {#if $revoked}<p class="pair-error revoked" role="status">This device is no longer paired. It was revoked or its pairing expired.</p>{/if}
    <p class="muted body-sm">Run <code>agent ui pair</code> on the host, then enter the code it prints.</p>
    <form onsubmit={submit}>
      <label class="code-field" class:code-error={!!error}>
        <span class="sr-only">Pairing code</span>
        <input
          id="pair-code"
          type="text"
          inputmode="text"
          autocapitalize="characters"
          autocomplete="one-time-code"
          spellcheck="false"
          maxlength="9"
          bind:value={code}
          disabled={busy}
          aria-describedby={error ? 'pair-error' : 'pair-hint'}
        />
        <span class="code-display" aria-hidden="true">
          {#each [0, 1, 2, 3, -1, 4, 5, 6, 7] as i}
            {#if i === -1}
              <span class="code-sep"></span>
            {:else}
              <span class="code-char" class:filled={i < parts.length} class:next={i === parts.length}>{parts[i] || '\u00A0'}</span>
            {/if}
          {/each}
        </span>
      </label>
      {#if error}
        <p id="pair-error" class="pair-error" role="alert">{error}</p>
      {:else}
        <p id="pair-hint" class="meta">Eight letters and digits, valid for ten minutes.</p>
      {/if}
      <button type="submit" class="btn primary" disabled={parts.length !== 8 || busy}>
        {busy ? 'Pairing' : 'Pair device'}
      </button>
    </form>
    <p class="meta rule">Read only for 30 days. Chat and terminal grants are separate.</p>
  </div>
</main>

<style>
  .pairing-screen {
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 100dvh;
    padding: var(--space-5);
    background: var(--bg-canvas);
  }
  .pairing-card {
    width: 100%;
    max-width: 360px;
    background: var(--bg-surface);
    border: 1px solid var(--line);
    border-radius: var(--r-lg);
    padding: var(--space-6);
    box-shadow: var(--shadow-sm);
  }
  .pairing-card :global(.mark) {
    display: block;
    margin-bottom: var(--space-4);
  }
  .pairing-card h1 {
    font-size: var(--text-lg);
    font-weight: 600;
    margin: 0 0 var(--space-2) 0;
  }
  form { display: grid; gap: var(--space-3); margin-top: var(--space-4); }
  form .btn { justify-self: start; }
  .code-field { position: relative; display: block; cursor: text; }
  .code-field input {
    position: absolute;
    inset: 0;
    width: 100%;
    opacity: 0;
    font-size: 16px;
    caret-color: transparent;
  }
  .code-display {
    display: flex;
    gap: 6px;
    align-items: center;
    font-family: var(--font-mono);
    font-size: 1.375rem;
    font-variant-numeric: tabular-nums;
  }
  .code-char {
    display: flex;
    flex: 1 1 0;
    max-width: 36px;
    align-items: center;
    justify-content: center;
    height: 44px;
    border-bottom: 2px solid var(--line-strong);
    color: var(--ink);
  }
  .code-char.filled { border-color: var(--accent); }
  .code-field:focus-within .code-char.next { border-color: var(--accent); background: var(--accent-soft, transparent); }
  .code-sep { width: 10px; flex: none; }
  .code-error .code-display { animation: shake 0.3s ease; }
  .code-error .code-char { border-color: var(--blocked); }
  @keyframes shake {
    0%, 100% { transform: translateX(0); }
    25% { transform: translateX(-4px); }
    75% { transform: translateX(4px); }
  }
  .pair-error {
    color: var(--blocked);
    font-size: var(--text-sm);
    margin: 0;
  }
  .rule { margin-top: var(--space-5); }
  .revoked { margin-bottom: var(--space-2); }
</style>