<script lang="ts">
  let { size = 22 }: { size?: number } = $props();
</script>

<svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
  <rect width="24" height="24" rx="6" fill="var(--bg-elevated)" stroke="var(--line-strong)" stroke-width="1.2" />
  <rect x="4.5" y="5" width="4.5" height="14" rx="1.4" fill="var(--ink-faint)" opacity="0.7" />
  <rect x="11" y="5" width="8.5" height="8" rx="1.5" fill="var(--accent)" />
  <rect x="11" y="15" width="8.5" height="4" rx="1.4" fill="var(--ink-secondary)" opacity="0.55" />
</svg>
