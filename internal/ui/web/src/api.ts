import { derived, get, writable } from 'svelte/store';
import type { ChatWriteResponse, EventHint, HostUsage, Message, Messages, ProjectDetail, SearchResponse, SentItem, Snapshot } from './types';

export type ConversationSource = 'loading' | 'ready' | 'unavailable' | 'missing-turn';

type Room = { page: Messages; items: Message[]; before?: string; after?: string };
export const snapshot = writable<Snapshot>();
export const projects = writable<Record<string, ProjectDetail>>({});
export const rooms = writable<Record<string, Room>>({});
const SENT_STORAGE_KEY = 'agent-cockpit.sent.v1';

function loadStoredSent(): Record<string, SentItem[]> {
  try {
    const raw = localStorage.getItem(SENT_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object') return {};
    const out: Record<string, SentItem[]> = {};
    for (const [roomId, list] of Object.entries(parsed)) {
      if (!Array.isArray(list)) continue;
      const valid = list.filter((x): x is SentItem =>
        !!x && typeof x === 'object' &&
        typeof (x as SentItem).actionId === 'string' &&
        typeof (x as SentItem).text === 'string' &&
        typeof (x as SentItem).status === 'string' &&
        typeof (x as SentItem).at === 'string'
      ).map(x => x.status === 'sending' ? { ...x, status: 'uncertain' as const, reason: 'Reloaded before the send finished. Check the chat before sending again.' } : x);
      if (valid.length) out[roomId] = valid.slice(-10);
    }
    return out;
  } catch {
    return {};
  }
}

function persistSent(all: Record<string, SentItem[]>) {
  try {
    const compact: Record<string, SentItem[]> = {};
    for (const [roomId, list] of Object.entries(all)) {
      if (list.length) compact[roomId] = list.slice(-10);
    }
    localStorage.setItem(SENT_STORAGE_KEY, JSON.stringify(compact));
  } catch { /* Storage is optional. */ }
}

export const sentByRoom = writable<Record<string, SentItem[]>>(loadStoredSent());
sentByRoom.subscribe(persistSent);

const ANSWERED_STORAGE_KEY = 'agent-cockpit.answered.v1';
export type AnsweredRecord = { at: string; actionId: string };

function loadStoredAnswered(): Record<string, AnsweredRecord> {
  try {
    const raw = localStorage.getItem(ANSWERED_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object') return {};
    const out: Record<string, AnsweredRecord> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (v && typeof v === 'object' && typeof (v as AnsweredRecord).at === 'string' && typeof (v as AnsweredRecord).actionId === 'string') {
        out[k] = v as AnsweredRecord;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export const answeredByRoom = writable<Record<string, AnsweredRecord>>(loadStoredAnswered());
answeredByRoom.subscribe(all => {
  try { localStorage.setItem(ANSWERED_STORAGE_KEY, JSON.stringify(all)); } catch { /* Storage is optional. */ }
});

export function isAttentionAnswered(
  conversationId: string,
  attentionAt: string,
  answeredMap: Record<string, AnsweredRecord>,
  sentMap: Record<string, SentItem[]>,
  roomsMap: Record<string, Room>
): boolean {
  const attMs = Date.parse(attentionAt);
  const afterAtt = (at: string | undefined) => !at || Number.isNaN(attMs) || Number.isNaN(Date.parse(at)) || Date.parse(at) >= attMs - 5_000;
  const local = answeredMap[conversationId];
  if (local && afterAtt(local.at)) return true;
  const sent = sentMap[conversationId];
  if (sent?.some(s => (s.status === 'queued' || s.status === 'delivered') && afterAtt(s.at))) return true;
  const receipts = roomsMap[conversationId]?.page.receipts;
  if (receipts?.some(r => (r.status === 'queued' || r.status === 'delivered') && afterAtt(r.at))) return true;
  return false;
}
export const health = writable<'loading' | 'ready' | 'stale' | 'unavailable'>('loading');

// The project, its own conversation and the task conversation the screens open by default.
// Fixtures pin the synthetic workbench, live mode follows the snapshot and the route. Focus starts
// empty so nothing from the fixtures shows before either source answers.
export type Focus = { project: string; main: string; task: string };
export const fixtureFocus: Focus = { project: 'workbench', main: 'wb-main', task: 'wb-t12' };
export const focus = writable<Focus>({ project: '', main: '', task: '' });
export const live = derived(snapshot, value => value?.mode === 'live');

const ULID_ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

// Generates a Crockford Base32 ULID matching ops.ValidActionID.
export function newActionId(): string {
  const bytes = new Uint8Array(16);
  const now = BigInt(Date.now());
  for (let i = 5; i >= 0; i--) {
    bytes[i] = Number((now >> BigInt((5 - i) * 8)) & 0xffn);
  }
  crypto.getRandomValues(bytes.subarray(6));
  let out = '';
  for (let i = 0; i < 26; i++) {
    let val = 0;
    for (let j = 0; j < 5; j++) {
      const bit = i * 5 + j - 2;
      val <<= 1;
      if (bit >= 0 && ((bytes[bit >> 3] >> (7 - (bit & 7))) & 1) === 1) {
        val |= 1;
      }
    }
    out += ULID_ALPHABET[val];
  }
  return out;
}

async function handleResponse(response: Response): Promise<Response> {
  if (!response.ok) throw new Error(`read failed (${response.status})`);
  return response;
}

const inflight = new Map<string, Promise<unknown>>();
async function read<T>(path: string): Promise<T> {
  const pending = inflight.get(path);
  if (pending) return pending as Promise<T>;
  const request = fetch('/api/v1/' + path, { cache: 'no-store', redirect: 'error' })
    .then(handleResponse)
    .then(response => response.json() as Promise<T>)
    .finally(() => inflight.delete(path));
  inflight.set(path, request);
  return request;
}

// Shared pool usage for the whole host. undefined while loading, null when the host has none.
export const hostUsage = writable<HostUsage | null | undefined>();
export function refreshUsage() {
  return read<HostUsage>('usage').then(value => hostUsage.set(value), () => hostUsage.set(null));
}

export function refreshProject(id: string) {
  return read<ProjectDetail>('projects/' + encodeURIComponent(id)).then(project => {
    projects.update(old => ({ ...old, [id]: project }));
  });
}

export async function searchConversations(query: string, signal?: AbortSignal): Promise<SearchResponse> {
  const response = await fetch('/api/v1/search?' + new URLSearchParams({ q: query }), {
    cache: 'no-store',
    redirect: 'error',
    signal,
  });
  await handleResponse(response);
  return response.json() as Promise<SearchResponse>;
}

function reconcileSent(roomId: string, page: Messages) {
  const receipts = page.receipts;
  if (!receipts?.length) return;
  const byId = new Map(receipts.map(r => [r.id, r]));
  sentByRoom.update(all => {
    const list = all[roomId];
    if (!list?.length) return all;
    let changed = false;
    const next = list.map(item => {
      const r = byId.get(item.actionId);
      if (!r) return item;
      if (r.status === 'delivered' && item.status !== 'delivered') {
        changed = true;
        return { ...item, status: 'delivered' as const, reason: undefined, retryable: false };
      }
      if (r.status === 'failed' && item.status !== 'failed') {
        changed = true;
        return { ...item, status: 'failed' as const, reason: 'Agent could not accept this message.', retryable: false };
      }
      if (r.status === 'queued' && item.status === 'sending') {
        changed = true;
        return { ...item, status: 'queued' as const };
      }
      return item;
    });
    return changed ? { ...all, [roomId]: next } : all;
  });
}

export async function refreshRoom(id: string, direction?: 'before' | 'after') {
  const current = get(rooms)[id];
  const cursor = direction === 'before' ? current?.before : current?.after;
  if (direction && !cursor) return;
  const limit = get(live) ? '30' : '6';
  const query = '?' + new URLSearchParams(direction ? { limit, [direction]: cursor! } : { limit });
  const page = await read<Messages>(`conversations/${encodeURIComponent(id)}/messages${query}`);
  rooms.update(old => {
    const entry = old[id];
    const previous = entry?.items ?? [];
    const combined = direction === 'before' ? [...page.messages, ...previous] : [...previous, ...page.messages];
    const entries = new Map(combined.map(message => [message.id, message]));
    const items = [...entries.values()].sort((a, b) => a.at.localeCompare(b.at));
    return {
      ...old,
      [id]: {
        page, items,
        before: direction === 'before' ? page.beforeCursor : entry ? entry.before : page.beforeCursor,
        after: direction === 'before' ? entry?.after : (page.afterCursor || entry?.after)
      }
    };
  });
  reconcileSent(id, page);
}

function upsertSent(roomId: string, item: SentItem) {
  sentByRoom.update(all => {
    const list = all[roomId] ?? [];
    const idx = list.findIndex(x => x.actionId === item.actionId);
    const next = idx >= 0 ? list.map((x, i) => i === idx ? item : x) : [...list.slice(-9), item];
    return { ...all, [roomId]: next };
  });
}

export function discardSent(roomId: string, actionId: string) {
  sentByRoom.update(all => {
    const list = all[roomId];
    if (!list?.length) return all;
    const next = list.filter(x => x.actionId !== actionId);
    if (next.length === list.length) return all;
    const copy = { ...all };
    if (next.length) copy[roomId] = next;
    else delete copy[roomId];
    return copy;
  });
}

export async function sendChatMessage(conversationId: string, text: string, steer: boolean, reuseActionId?: string): Promise<SentItem> {
  const trimmed = text.trim();
  const actionId = reuseActionId ?? newActionId();
  const pending: SentItem = { actionId, text: trimmed, steer, status: 'sending', at: new Date().toISOString() };
  upsertSent(conversationId, pending);
  try {
    const response = await fetch(`/api/v1/conversations/${encodeURIComponent(conversationId)}/messages`, {
      method: 'POST',
      cache: 'no-store',
      redirect: 'error',
      headers: {
        'Content-Type': 'application/json',
        'X-Cockpit-Action': 'chat.send',
        'Idempotency-Key': actionId
      },
      body: JSON.stringify({ text: trimmed, steer })
    });
    let data: ChatWriteResponse = {};
    try { data = await response.json() as ChatWriteResponse; } catch { /* non-JSON error body */ }
    let settled: SentItem;
    if (response.ok) {
      const delivery = data.delivery === 'delivered' ? 'delivered' : 'queued';
      settled = { ...pending, status: delivery, reason: data.error?.message, retryable: false };
    } else if (data.delivery === 'uncertain') {
      settled = { ...pending, status: 'uncertain', reason: data.error?.message ?? 'Send state is uncertain. Check the chat before sending again.', retryable: false };
    } else {
      settled = { ...pending, status: 'failed', reason: data.error?.message ?? `Could not send message (${response.status}).`, retryable: response.status >= 500 };
    }
    upsertSent(conversationId, settled);
    if (response.ok) {
      answeredByRoom.update(old => ({ ...old, [conversationId]: { at: settled.at, actionId: settled.actionId } }));
      const hasAfter = !!get(rooms)[conversationId]?.after;
      void refreshRoom(conversationId, hasAfter ? 'after' : undefined).catch(() => {});
    }
    return settled;
  } catch {
    const failed: SentItem = { ...pending, status: 'failed', reason: 'Could not send. Tap Retry to try again without duplicates.', retryable: true };
    upsertSent(conversationId, failed);
    return failed;
  }
}

export async function ensureAnchor(id: string, messageId: string) {
  for (let page = 0; page < 20; page++) {
    const room = get(rooms)[id];
    if (room?.items.some(item => item.id === messageId) || !room?.before) return;
    await refreshRoom(id, 'before');
  }
}

async function resnapshot() {
  const initial = await read<Snapshot>('snapshot');
  snapshot.set(initial);
  const active = new Set(initial.attention.map(a => a.conversationId));
  answeredByRoom.update(old => {
    let changed = false;
    const next: Record<string, AnsweredRecord> = {};
    for (const [k, v] of Object.entries(old)) {
      if (active.has(k)) next[k] = v;
      else changed = true;
    }
    return changed ? next : old;
  });
  return initial;
}

export function startFeed(): { stop: () => void; first: Promise<Snapshot> } {
  let stream: EventSource | undefined;
  let stopped = false;
  let interrupted = false;
  let refreshSequence = 0;
  const fail = () => {
    if (stopped) return;
    interrupted = true;
    refreshSequence++;
    health.set(get(snapshot) ? 'stale' : 'unavailable');
  };
  const reset = () => {
    const seq = ++refreshSequence;
    const roomIds = Object.keys(get(rooms));
    const projectIds = Object.keys(get(projects));
    void Promise.all([
      resnapshot(),
      ...roomIds.map(id => refreshRoom(id)),
      ...projectIds.map(refreshProject),
      ...(get(hostUsage) !== undefined ? [refreshUsage()] : [])
    ]).then(() => {
      if (stopped || seq !== refreshSequence) return;
      interrupted = false;
      health.set('ready');
    }, () => { if (seq === refreshSequence) fail(); });
  };
  const first = resnapshot();
  void first.then(data => {
    if (stopped) return;
    stream = new EventSource('/api/v1/events?' + new URLSearchParams({ cursor: data.eventCursor }));
    let connected = false;
    stream.onopen = () => {
      // A feed started again after a dropped network refreshes what was already loaded.
      if (connected || interrupted || Object.keys(get(rooms)).length) reset();
      else health.set('ready');
      connected = true;
    };
    stream.onerror = fail;
    stream.addEventListener('reset', reset);
    stream.addEventListener('resource.changed', reset);
    stream.addEventListener('chat.appended', event => {
      try {
        const hint = JSON.parse(event.data) as EventHint;
        if (typeof hint.id === 'string' && Object.hasOwn(get(rooms), hint.id)) {
          const hasAfter = !!get(rooms)[hint.id]?.after;
          void refreshRoom(hint.id, hasAfter ? 'after' : undefined).catch(fail);
        }
      } catch { /* Unknown event payloads are ignorable hints. */ }
    });
  }).catch(fail);
  return { stop: () => { stopped = true; stream?.close(); }, first };
}
