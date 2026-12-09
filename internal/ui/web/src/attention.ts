import type { Attention } from './types';

export function sortAttention(items: Attention[]): Attention[] {
  const rank = (k: Attention['kind']) => (k === 'blocker' ? 0 : k === 'decision' ? 1 : 2);
  return [...items].sort((a, b) => {
    const r = rank(a.kind) - rank(b.kind);
    if (r !== 0) return r;
    return b.at.localeCompare(a.at);
  });
}

export function splitAttention(items: Attention[]): { decisions: Attention[]; replies: Attention[] } {
  const sorted = sortAttention(items);
  return {
    decisions: sorted.filter((i) => i.kind !== 'ready'),
    replies: sorted.filter((i) => i.kind === 'ready'),
  };
}
