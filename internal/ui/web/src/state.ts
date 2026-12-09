import { writable } from 'svelte/store';
import type { Note } from './types';

export type Screen = 'inbox' | 'pulse' | 'projects' | 'search' | 'chat';
export type Route = {
  screen: Screen;
  conversationId?: string;
  scrollMode?: 'bottom' | 'latest-reply' | 'message';
  targetMessageId?: string;
};

export type ThemeChoice = 'dark' | 'light';
export type InspectorTab = 'tasks' | 'notes' | 'diffs' | 'inbox';
export type ActionModalState =
  | { kind: 'closed' }
  | { kind: 'new-task'; projectId: string }
  | { kind: 'scratch' };

export const drafts = writable<Record<string, string>>({});
export const updateReady = writable<boolean>(false);
export const inspectorOpen = writable<boolean>(false);
export const inspectorTab = writable<InspectorTab>('tasks');
export const sidebarOpen = writable<boolean>(true);
export const focusMode = writable<boolean>(false);
export const paletteOpen = writable<boolean>(false);
export const actionModal = writable<ActionModalState>({ kind: 'closed' });
export const activeNote = writable<{ projectId: string; note: Note } | null>(null);
export const toast = writable<{ id: number; text: string; tone: 'info' | 'ok' | 'err' } | null>(null);

let toastSeq = 0;
let toastTimer: ReturnType<typeof setTimeout> | undefined;
export function showToast(text: string, tone: 'info' | 'ok' | 'err' = 'info') {
  const id = ++toastSeq;
  toast.set({ id, text, tone });
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toast.update((cur) => (cur?.id === id ? null : cur));
  }, 3600);
}

function initialTheme(): ThemeChoice {
  try {
    const saved = localStorage.getItem('agent-cockpit.theme');
    if (saved === 'light' || saved === 'dark') return saved;
  } catch { /* ignore */ }
  return typeof matchMedia !== 'undefined' && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

export const theme = writable<ThemeChoice>(initialTheme());

export function applyTheme(next: ThemeChoice) {
  theme.set(next);
  document.documentElement.dataset.theme = next;
  const cs = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
  if (cs) cs.content = next;
  document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]').forEach((m) => {
    m.content = next === 'dark' ? '#09090B' : '#FAFAF9';
  });
  try { localStorage.setItem('agent-cockpit.theme', next); } catch { /* ignore */ }
}

export function toggleTheme() {
  let current: ThemeChoice = 'dark';
  theme.subscribe((v) => { current = v; })();
  applyTheme(current === 'dark' ? 'light' : 'dark');
}

export function parseHash(hash: string): Route {
  const clean = hash.replace(/^#\/?/, '').trim();
  if (!clean || clean === 'inbox' || clean === 'needs') return { screen: 'inbox' };
  if (clean === 'pulse' || clean === 'today' || clean === 'usage') return { screen: 'pulse' };
  if (clean === 'projects' || clean === 'chats') return { screen: 'projects' };
  if (clean === 'search') return { screen: 'search' };
  if (clean.startsWith('chat/')) {
    const rest = clean.slice(5);
    const [idPart, q] = rest.split('?');
    const id = decodeURIComponent(idPart);
    const params = new URLSearchParams(q ?? '');
    const msg = params.get('msg') ?? undefined;
    const unread = params.get('open') === 'reply';
    return {
      screen: 'chat',
      conversationId: id,
      scrollMode: msg ? 'message' : unread ? 'latest-reply' : 'bottom',
      targetMessageId: msg,
    };
  }
  if (clean.startsWith('board/') || clean.startsWith('parallel/')) {
    const id = decodeURIComponent(clean.slice(clean.indexOf('/') + 1));
    return { screen: 'chat', conversationId: id, scrollMode: 'bottom' };
  }
  return { screen: 'inbox' };
}

export const route = writable<Route>(typeof location !== 'undefined' ? parseHash(location.hash) : { screen: 'inbox' });
export const prevNonChat = writable<Screen>('inbox');

export function navigate(next: Route) {
  let cur: Route = { screen: 'inbox' };
  route.subscribe((v) => { cur = v; })();
  if (cur.screen !== 'chat' && next.screen === 'chat') {
    prevNonChat.set(cur.screen);
  }
  let targetHash = '#' + next.screen;
  if (next.screen === 'chat' && next.conversationId) {
    targetHash = '#chat/' + encodeURIComponent(next.conversationId);
    if (next.targetMessageId) targetHash += '?msg=' + encodeURIComponent(next.targetMessageId);
    else if (next.scrollMode === 'latest-reply') targetHash += '?open=reply';
  }
  if (typeof location !== 'undefined' && location.hash !== targetHash) {
    location.hash = targetHash;
  }
  route.set(next);
}

export function goBackFromChat() {
  let back: Screen = 'projects';
  prevNonChat.subscribe((v) => { back = v; })();
  navigate({ screen: back });
}
