<script lang="ts">
  import Icon from './Icon.svelte';
  import { href } from './state';
  const screens = [
    { view: 'needs', title: 'Needs you' },
    { view: 'review', title: 'Workbench' },
    { view: 'today', title: 'Today' },
    { view: 'terminal', title: 'Terminal snapshot' }
  ] as const;
</script>

<main class="page-landing">
  <div class="landing">
    <h1>Rex cockpit</h1>
    <nav class="tour" aria-label="Cockpit views">
      {#each screens as screen (screen.view)}
        <a class="tile" href={href(screen.view)}>{screen.title}<Icon name="arrow"/></a>
      {/each}
    </nav>
  </div>
</main>
