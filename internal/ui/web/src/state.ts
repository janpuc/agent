import { get, readable, writable } from 'svelte/store';
import { focus, live } from './api';
import type { Attention, Message, Status } from './types';

export const views = ['home', 'needs', 'projects', 'chat', 'review', 'parallel', 'board', 'focus', 'today', 'usage', 'terminal'] as const;
// The four top level pages. Live mode shows them in the phone shell under 700 px and beside the
// workspace rail from 700 px.
export const pages = ['needs', 'today', 'projects', 'usage'] as const;
export type View = typeof views[number];
// unknown marks a hash that names no view, which the fallback view stands in for.
export type Route = { view: View; conversationId?: string; messageId?: string; unknown?: boolean };
export function readRoute(): Route {
  const [oldView, conversationId, messageId] = location.hash.slice(1).split('/');
  const aliases: Record<string, View> = { 'diff-pane': 'review', 'board-pane': 'board', 'side-chat': 'parallel' };
  let saved = 'review';
  try { if (localStorage.getItem('agent-cockpit.layout') === 'parallel') saved = 'parallel'; } catch { /* No local storage. */ }
  const fallback: View = matchMedia('(max-width: 699px)').matches ? 'needs' : saved === 'parallel' ? 'parallel' : 'review';
  const view = (views as readonly string[]).includes(oldView) ? oldView as View : aliases[oldView] ?? fallback;
  const id = (x?: string) => x && /^[a-zA-Z0-9_-]{1,64}$/.test(x) ? x : undefined;
  const unknown = location.hash.length > 1 && !(views as readonly string[]).includes(oldView) && !aliases[oldView];
  return { view, conversationId: id(conversationId), messageId: id(messageId), ...(unknown ? { unknown } : {}) };
}
export const route = writable<Route>(readRoute());
export function href(view: View, conversationId?: string, messageId?: string) {
  return '#' + [view, ...(conversationId ? [encodeURIComponent(conversationId)] : []), ...(messageId ? [encodeURIComponent(messageId)] : [])].join('/');
}
export function go(view: View, conversationId?: string, messageId?: string) {
  location.hash = href(view, conversationId, messageId);
}
export const returnAttention = writable<string>();
export type BackLink = { label: string; href: string };
const defaultBack: BackLink = { label: 'Needs you', href: '#needs' };
const projectsBack: BackLink = { label: 'Projects', href: '#projects' };
let backTrail: BackLink[] = [];
function fallbackBackFor(r: Route): BackLink {
  if (r.view === 'chat' && r.conversationId && !r.conversationId.includes('__')) return projectsBack;
  return defaultBack;
}
export const backLink = writable<BackLink>(fallbackBackFor(readRoute()));

function linkForRoute(r: Route): BackLink | undefined {
  if (r.view === 'projects') return projectsBack;
  if (r.view === 'needs') return defaultBack;
  if (r.view === 'today') return { label: 'Today', href: href('today') };
  if (r.view === 'usage') return { label: 'Usage', href: href('usage') };
  if (r.view === 'chat' && r.conversationId) {
    const label = r.conversationId.includes('__') ? r.conversationId.slice(r.conversationId.lastIndexOf('__') + 2) : r.conversationId;
    return { label, href: href('chat', r.conversationId) };
  }
  return undefined;
}

export function recordNavigation(prev: Route, next: Route) {
  if ((pages as readonly string[]).includes(next.view)) {
    backTrail = [];
    backLink.set(defaultBack);
    return;
  }
  if (next.view !== 'chat') return;
  if (prev.view === next.view && prev.conversationId === next.conversationId) {
    if (!backTrail.length) backLink.set(fallbackBackFor(next));
    return;
  }
  const nextHref = href('chat', next.conversationId);
  if (backTrail.length && backTrail[backTrail.length - 1].href === nextHref) {
    backTrail = backTrail.slice(0, -1);
    backLink.set(backTrail[backTrail.length - 1] ?? fallbackBackFor(next));
    return;
  }
  if ((pages as readonly string[]).includes(prev.view)) {
    const origin = linkForRoute(prev);
    if (origin) {
      backTrail = [origin];
      backLink.set(origin);
    }
    return;
  }
  if (prev.view === 'chat' && prev.conversationId && next.conversationId && !prev.conversationId.includes('__') && next.conversationId.startsWith(prev.conversationId + '__')) {
    const origin = linkForRoute(prev);
    if (origin && origin.href !== nextHref) {
      backTrail = [...backTrail.slice(-5), origin];
      backLink.set(origin);
    }
    return;
  }
  // Direct jump from a sibling or unrelated chat: never name the sibling chat as Back.
  backTrail = [];
  if (next.conversationId?.includes('__')) {
    const parentId = next.conversationId.slice(0, next.conversationId.indexOf('__'));
    backLink.set({ label: parentId, href: href('chat', parentId) });
  } else {
    backLink.set(fallbackBackFor(next));
  }
}
// Breakpoints, one consistent scheme for every live screen:
// - under 700 px (phones): the phone shell, full bleed, with the bottom tab bar
// - 700 to 1049 px (iPad portrait, zoomed or narrow Mac windows): the workspace rail beside a
//   full-width page or single chat pane, never the phone shell or bottom tab bar
// - from 1050 px (Mac, iPad landscape): the workspace rail beside a wide page, and chats in the
//   three-pane Work layout, a project beside its board and a task beside its project
// Only the fixture preview draws a phone frame.
const wideQuery = matchMedia('(min-width: 700px)');
export const wide = readable(wideQuery.matches, set => {
  const update = () => set(wideQuery.matches);
  wideQuery.addEventListener('change', update);
  return () => wideQuery.removeEventListener('change', update);
});
const splitQuery = matchMedia('(min-width: 1050px)');
export const split = readable(splitQuery.matches, set => {
  const update = () => set(splitQuery.matches);
  splitQuery.addEventListener('change', update);
  return () => splitQuery.removeEventListener('change', update);
});
export const updateReady = writable(false);
export const drafts = writable<Record<string, string>>({});
export const focusPhoneDraft = writable<string | undefined>();
export const openAtNewestReply = writable<string | undefined>();
export const previewReceipts = writable<Record<string, boolean>>({});
export const captureDraft = writable({ title: '', brief: '' });
export const messageActions = writable<{ message: Message; conversationId: string }>();
let modalOpener: HTMLElement | undefined;
let dialogHistoryEntry = false;
let closingFromHistory = false;
let navigatingFromDialog = false;

export function openDialog(id: string) {
  const next = document.getElementById(id);
  if (!(next instanceof HTMLDialogElement) || next.open) return;
  const prior: HTMLDialogElement | null = document.querySelector('dialog[open]');
  if (prior) {
    prior.close();
  } else {
    if (document.activeElement instanceof HTMLElement) modalOpener = document.activeElement;
    if (!dialogHistoryEntry) {
      try {
        history.pushState({ ...(history.state ?? {}), cockpitDialog: id }, '', location.href);
        dialogHistoryEntry = true;
      } catch { /* History state is optional. */ }
    }
  }
  next.showModal();
  // Without a field to type in, the dialog itself takes focus, so opening it does not ring the
  // close button. Tab still reaches every control.
  if (!next.querySelector('[autofocus]')) next.focus({ preventScroll: true });
}
export function closeDialog({ currentTarget }: Event) {
  if (!(currentTarget instanceof HTMLDialogElement)) return;
  if (document.querySelector('dialog[open]')) return;
  const navigating = navigatingFromDialog;
  const shouldPop = dialogHistoryEntry && !closingFromHistory && !navigating;
  dialogHistoryEntry = false;
  closingFromHistory = false;
  navigatingFromDialog = false;
  if (shouldPop) {
    try { history.back(); } catch { /* Ignore history errors. */ }
  }
  if (!navigating && modalOpener?.isConnected) modalOpener.focus({ preventScroll: true });
  modalOpener = undefined;
}
export function dismiss(event?: Event) {
  if (event?.currentTarget instanceof HTMLAnchorElement) {
    navigatingFromDialog = true;
  }
  document.querySelector<HTMLDialogElement>('dialog[open]')?.close();
}
export function closeDialogsOnNavigation() {
  const open = document.querySelectorAll<HTMLDialogElement>('dialog[open]');
  if (!open.length) return;
  closingFromHistory = true;
  dialogHistoryEntry = false;
  modalOpener = undefined;
  open.forEach(d => d.close());
}
export function jumpToPhoneDraft(conversationId: string) {
  closeDialogsOnNavigation();
  focusPhoneDraft.set(conversationId);
  const current = get(route);
  if (current.view !== 'chat' || (current.conversationId ?? get(focus).task) !== conversationId) go('chat', conversationId);
}
export function openSource(source: Attention) {
  closeDialogsOnNavigation();
  // The blocker dialog is a fixture preview. A live blocker opens its source turn like the rest.
  if (source.kind === 'blocker' && !get(live)) {
    openDialog('blocker');
  } else {
    returnAttention.set(source.id);
    openAtNewestReply.set(source.kind === 'ready' ? source.conversationId : undefined);
    go('chat', source.conversationId, source.messageId);
  }
}

const zone = 'Europe/Warsaw';
const clock = new Intl.DateTimeFormat('en-GB', { timeZone: zone, hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const date = new Intl.DateTimeFormat('en-GB', { timeZone: zone, weekday: 'long', day: 'numeric', month: 'long' });
const offset = new Intl.DateTimeFormat('en-GB', { timeZone: zone, timeZoneName: 'shortOffset' });
// A time the host could not give arrives as an empty string. Intl throws on an invalid date, which
// stops the whole page, so every label reads as a dash instead.
const valid = (at: string) => !Number.isNaN(new Date(at).getTime());
export const zoneLabel = (at: string) => !valid(at) ? '' : offset.formatToParts(new Date(at)).some(p => p.type === 'timeZoneName' && p.value === 'GMT+2') ? 'CEST' : 'CET';
export const timeLabel = (at: string) => !valid(at) ? 'unknown' : `${clock.format(new Date(at))}\u00a0${zoneLabel(at)}`;
export const percentLabel = (value: number) => `${value}%`;
const weekday = new Intl.DateTimeFormat('en-GB', { timeZone: zone, weekday: 'short' });
const calendarDay = new Intl.DateTimeFormat('en-CA', { timeZone: zone, year: 'numeric', month: '2-digit', day: '2-digit' });
// A time on another day than the observation names its weekday, so a weekly reset or an older
// baseline does not read as today.
const longDay = new Intl.DateTimeFormat('en-GB', { timeZone: zone, weekday: 'short', day: 'numeric', month: 'short' });
// A time six or more days away names its date, so a monthly reset never reads as this week.
export const dayTimeLabel = (at: string, observedAt: string) =>
  valid(at) && valid(observedAt) && Math.abs(new Date(at).getTime() - new Date(observedAt).getTime()) >= 6 * 864e5 ?
    `${longDay.format(new Date(at))}, ${timeLabel(at)}` : nearDayTimeLabel(at, observedAt);
const nearDayTimeLabel = (at: string, observedAt: string) =>
  !valid(at) ? 'unknown' : !valid(observedAt) ? timeLabel(at) : calendarDay.format(new Date(at)) === calendarDay.format(new Date(observedAt)) ? timeLabel(at) : `${weekday.format(new Date(at))} ${timeLabel(at)}`;
// plainText reads a markdown turn as one line of prose for snippets: no emphasis marks, code
// ticks, headings, list markers or link targets.
export const plainText = (markdown: string) => markdown
  .replace(/```[\s\S]*?```/g, ' ')
  .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
  .replace(/^\s{0,3}(?:#{1,6}\s+|>\s?|[-*+]\s+|\d+[.)]\s+)/gm, '')
  .replace(/(\*\*|__|\*|_|`|~~)(?=\S)([^]*?\S)\1/g, '$2')
  .replace(/`/g, '')
  .replace(/\s+/g, ' ')
  .trim();
// snippet starts a plain text at the word before the first match, so the match shows near the top
// of a clamped line.
export function snippet(text: string, term: string, lead = 48) {
  const at = text.toLowerCase().indexOf(term.toLowerCase());
  if (at <= lead) return text;
  const start = text.lastIndexOf(' ', at - lead);
  return text.slice(start < 0 ? 0 : start + 1);
}
// A usage window key such as week:fable or 5h:claude+gpt reads as Week, Fable or 5 hour window, Claude and GPT.
const windowNames: Record<string, string> = { '5h': '5 hour window', day: 'Day', week: 'Week', month: 'Month' };
const scopeNames: Record<string, string> = { gpt: 'GPT', claude: 'Claude', gemini: 'Gemini', fable: 'Fable' };
export function windowLabel(key: string) {
  const [base, scope] = key.split(':');
  const name = windowNames[base] ?? base.charAt(0).toUpperCase() + base.slice(1);
  if (!scope) return name;
  return name + ', ' + scope.split('+').map(part => scopeNames[part] ?? part.charAt(0).toUpperCase() + part.slice(1)).join(' and ');
}
// untilLabel says how long until a time, in hours and minutes under a day, else in days.
export function untilLabel(at: string, now: string) {
  if (!valid(at) || !valid(now)) return '';
  const minutes = Math.max(0, Math.round((new Date(at).getTime() - new Date(now).getTime()) / 60000));
  if (minutes < 60) return countLabel(minutes, 'minute');
  if (minutes < 24 * 60) {
    const rest = minutes % 60;
    return countLabel(Math.floor(minutes / 60), 'hour') + (rest ? ' ' + countLabel(rest, 'minute') : '');
  }
  return countLabel(Math.round(minutes / 1440), 'day');
}
// ageLabel says how long ago a time was, for a stale source.
export function ageLabel(at: string, now: string) {
  if (!valid(at) || !valid(now)) return 'at an unknown time';
  const minutes = Math.max(0, Math.round((new Date(now).getTime() - new Date(at).getTime()) / 60000));
  if (minutes < 60) return countLabel(minutes, 'minute') + ' ago';
  const hours = Math.round(minutes / 60);
  return hours < 48 ? countLabel(hours, 'hour') + ' ago' : countLabel(Math.round(hours / 24), 'day') + ' ago';
}
// Search timestamps show clock time for today, and relative age plus absolute date for older days.
export function searchTimeLabel(at: string, observedAt: string) {
  if (!valid(at)) return 'unknown';
  const d = new Date(at);
  if (!valid(observedAt) || calendarDay.format(d) === calendarDay.format(new Date(observedAt))) {
    return timeLabel(at);
  }
  return `${ageLabel(at, observedAt)}, ${longDay.format(d)}, ${timeLabel(at)}`;
}
export function highlightParts(text: string, term: string): { text: string; hit: boolean }[] {
  const q = term.trim();
  if (!q) return [{ text, hit: false }];
  const escaped = q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp(`(${escaped})`, 'gi');
  const parts = text.split(re).filter(Boolean);
  const lower = q.toLowerCase();
  return parts.map(part => ({ text: part, hit: part.toLowerCase() === lower }));
}
export const countLabel = (count: number, singular: string, plural = singular + 's') =>
  `${count.toLocaleString('en-GB')}\u00a0${count === 1 ? singular : plural}`;
export function dayLabel(at: string) {
  if (!valid(at)) return 'Today';
  const parts = date.formatToParts(new Date(at));
  const part = (type: string) => parts.find(value => value.type === type)?.value;
  return `${part('weekday')}, ${part('day')} ${part('month')}`;
}
export function calendarDayKey(at: string): string {
  return valid(at) ? calendarDay.format(new Date(at)) : '';
}
export function chatDayLabel(at: string, observedAt?: string): string {
  const key = calendarDayKey(at);
  if (!key) return '';
  const obsKey = observedAt && valid(observedAt) ? calendarDayKey(observedAt) : calendarDayKey(new Date().toISOString());
  return key === obsKey ? 'Today' : dayLabel(at);
}
export function dayDividerBefore(messages: readonly Message[], index: number, observedAt?: string): string {
  const cur = calendarDayKey(messages[index]?.at ?? '');
  if (!cur) return '';
  for (let i = index - 1; i >= 0; i--) {
    const prev = calendarDayKey(messages[i].at);
    if (prev) return prev === cur ? '' : chatDayLabel(messages[index].at, observedAt);
  }
  const obsKey = observedAt && valid(observedAt) ? calendarDayKey(observedAt) : calendarDayKey(new Date().toISOString());
  const spansMultiple = messages.some(m => {
    const k = calendarDayKey(m.at);
    return !!k && k !== cur;
  });
  return cur !== obsKey || spansMultiple ? chatDayLabel(messages[index].at, observedAt) : '';
}
export const statusClass: Record<Status, string> = { working: 'pass', idle: '', waiting: 'wait', blocked: 'block', stopped: '', unknown: '', closing: 'wait', closed: '' };
// One label per status on every screen. waiting means items need Jan, closing that the task is ready to close.
export const statusLabel: Record<Status, string> = { working: 'Working', idle: 'Idle', waiting: 'Needs you', blocked: 'Blocked', stopped: 'Stopped', unknown: 'Unknown', closing: 'Ready to close', closed: 'Closed' };
export const attentionClass = { blocker: 'block', decision: 'wait', ready: 'pass' };

export function isReplyToRead(conversationId: string, attention: readonly Attention[]): boolean {
  const mine = attention.filter(a => a.conversationId === conversationId);
  return mine.some(a => a.kind === 'ready') && !mine.some(a => a.kind !== 'ready');
}

export function conversationHeaderStatus(conversationId: string, pageStatus: Status, attention: readonly Attention[], answered = false): { cls: string; label: string } {
  if (pageStatus === 'waiting') {
    if (answered) return { cls: 'pass', label: 'Answer sent' };
    if (isReplyToRead(conversationId, attention)) return { cls: 'pass', label: 'Reply to read' };
  }
  return { cls: statusClass[pageStatus], label: statusLabel[pageStatus] };
}

export type Theme = 'system' | 'light' | 'dark';
function preference(): Theme {
  try {
    const stored = localStorage.getItem('agent-cockpit.theme');
    return stored === 'light' || stored === 'dark' ? stored : 'system';
  } catch { return 'system'; }
}
const systemTheme = matchMedia('(prefers-color-scheme: dark)');
function syncThemeChrome(value: Theme) {
  const scheme = value === 'system' ? (systemTheme.matches ? 'dark' : 'light') : value;
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', scheme);
  const color = getComputedStyle(document.documentElement).getPropertyValue('--bg-canvas').trim();
  if (color) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color);
}
export const theme = writable<Theme>(preference());
systemTheme.addEventListener('change', () => syncThemeChrome(get(theme)));
theme.subscribe(value => {
  if (value === 'system') delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = value;
  syncThemeChrome(value);
  try {
    if (value === 'system') localStorage.removeItem('agent-cockpit.theme');
    else localStorage.setItem('agent-cockpit.theme', value);
  } catch { /* Presentation works without storage. */ }
});
// The band toggle steps through system, light and dark.
export const themeOrder: readonly Theme[] = ['system', 'light', 'dark'];
export const themeLabel: Record<Theme, string> = { system: 'System', light: 'Light', dark: 'Dark' };
export const nextTheme = (value: Theme) => themeOrder[(themeOrder.indexOf(value) + 1) % themeOrder.length];
export function toggleTheme() {
  theme.update(nextTheme);
}
