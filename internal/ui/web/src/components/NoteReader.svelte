<script lang="ts">
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import { activeNote } from '../state';
</script>

{#if $activeNote}
  <div class="modal-backdrop" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) activeNote.set(null); }}>
    <div class="modal-card wide" role="dialog" aria-modal="true" aria-label={$activeNote.note.title}>
      <div class="modal-head">
        <div class="head-title-wrap">
          <h2 class="mono">{$activeNote.note.title}</h2>
          <span class="insp-card-sub">{$activeNote.projectId}</span>
        </div>
        <button type="button" class="btn icon sm" aria-label="Close note" onclick={() => activeNote.set(null)}>
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="modal-body">
        <Markdown text={$activeNote.note.markdown} />
      </div>
    </div>
  </div>
{/if}
