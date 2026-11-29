import type { Attention } from './types';

// Every screen counts what needs Jan the same way: each attention item once, of every kind.
export const needsCount = (items: readonly Pick<Attention, 'kind'>[]) => items.length;

const kinds = [
  { kind: 'blocker', one: 'blocker', many: 'blockers' },
  { kind: 'decision', one: 'decision', many: 'decisions' },
  { kind: 'ready', one: 'reply to read', many: 'replies to read' }
] as const;

// triageLabel names the count of each kind, for example "1 decision and 1 reply to read".
export function triageLabel(items: readonly Pick<Attention, 'kind'>[]) {
  const parts = kinds.flatMap(({ kind, one, many }) => {
    const count = items.filter(item => item.kind === kind).length;
    return count ? [`${count}\u00a0${count === 1 ? one : many}`] : [];
  });
  return parts.length < 2 ? parts[0] ?? '' : `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`;
}
