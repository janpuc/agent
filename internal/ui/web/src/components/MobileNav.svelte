<script lang="ts">
  import Icon from './Icon.svelte';
  import { answeredByRoom, isAttentionAnswered, rooms, sentByRoom, snapshot } from '../api';
  import { navigate, route } from '../state';

  const unreadCount = $derived(
    ($snapshot?.attention ?? []).filter((a) => !isAttentionAnswered(a.conversationId, a.at, $answeredByRoom, $sentByRoom, $rooms)).length
  );
</script>

<nav class="mobile-nav" aria-label="Primary tabs">
  <button type="button" class="mobile-tab" class:active={$route.screen === 'inbox'} onclick={() => navigate({ screen: 'inbox' })}>
    <Icon name="inbox" size={20} />
    <span>Inbox</span>
    {#if unreadCount > 0}
      <span class="mobile-tab-badge">{unreadCount}</span>
    {/if}
  </button>
  <button type="button" class="mobile-tab" class:active={$route.screen === 'projects'} onclick={() => navigate({ screen: 'projects' })}>
    <Icon name="chat" size={20} />
    <span>Chats</span>
  </button>
  <button type="button" class="mobile-tab" class:active={$route.screen === 'pulse'} onclick={() => navigate({ screen: 'pulse' })}>
    <Icon name="pulse" size={20} />
    <span>Pulse</span>
  </button>
  <button type="button" class="mobile-tab" class:active={$route.screen === 'search'} onclick={() => navigate({ screen: 'search' })}>
    <Icon name="search" size={20} />
    <span>Search</span>
  </button>
</nav>
