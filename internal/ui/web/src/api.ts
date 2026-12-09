import { derived, get, writable } from 'svelte/store';
import type {
  ActionWriteResponse,
  ChatWriteResponse,
  EventHint,
  HostUsage,
  Message,
  Messages,
  Note,
  ProjectDetail,
  RepoDiff,
  SearchResponse,
  SentItem,
  Snapshot,
} from './types';
import { splitConvId } from './format';

export type Room = { page: Messages; items: Message[]; before?: string; after?: string };
export type AnsweredRecord = { at: string; actionId: string };

export const snapshot = writable<Snapshot | null>(null);
export const projects = writable<Record<string, ProjectDetail>>({});
export const rooms = writable<Record<string, Room>>({});
export const diffsByProject = writable<Record<string, RepoDiff[]>>({});
export const hostUsage = writable<HostUsage | null>(null);
export const health = writable<'loading' | 'ready' | 'stale' | 'unavailable'>('loading');
export const sseConnected = writable<boolean>(false);

const SENT_STORAGE_KEY = 'agent-cockpit.sent.v1';
const ANSWERED_STORAGE_KEY = 'agent-cockpit.answered.v1';

function loadStoredSent(): Record<string, SentItem[]> {
  try {
    const raw = localStorage.getItem(SENT_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object') return {};
    const out: Record<string, SentItem[]> = {};
    for (const [roomId, list] of Object.entries(parsed)) {
      if (!Array.isArray(list)) continue;
      const valid = list
        .filter((x): x is SentItem => !!x && typeof x === 'object' && typeof (x as SentItem).actionId === 'string' && typeof (x as SentItem).text === 'string' && typeof (x as SentItem).status === 'string' && typeof (x as SentItem).at === 'string')
        .map((x) => x.status === 'sending' ? { ...x, status: 'uncertain' as const, reason: 'Reloaded before send finished. Check the thread before sending again.' } : x);
      if (valid.length) out[roomId] = valid.slice(-10);
    }
    return out;
  } catch {
    return {};
  }
}

export const sentByRoom = writable<Record<string, SentItem[]>>(loadStoredSent());
sentByRoom.subscribe((all) => {
  try {
    const compact: Record<string, SentItem[]> = {};
    for (const [k, v] of Object.entries(all)) {
      if (v.length) compact[k] = v.slice(-10);
    }
    localStorage.setItem(SENT_STORAGE_KEY, JSON.stringify(compact));
  } catch { /* ignore */ }
});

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
answeredByRoom.subscribe((all) => {
  try { localStorage.setItem(ANSWERED_STORAGE_KEY, JSON.stringify(all)); } catch { /* ignore */ }
});

export function isAttentionAnswered(
  conversationId: string,
  attentionAt: string,
  answeredMap: Record<string, AnsweredRecord>,
  sentMap: Record<string, SentItem[]>,
  roomsMap: Record<string, Room>
): boolean {
  const attMs = Date.parse(attentionAt);
  const afterAtt = (at?: string) => !at || Number.isNaN(attMs) || Number.isNaN(Date.parse(at)) || Date.parse(at) >= attMs - 5_000;
  const local = answeredMap[conversationId];
  if (local && afterAtt(local.at)) return true;
  if (sentMap[conversationId]?.some((s) => (s.status === 'queued' || s.status === 'delivered') && afterAtt(s.at))) return true;
  if (roomsMap[conversationId]?.page.receipts?.some((r) => (r.status === 'queued' || r.status === 'delivered') && afterAtt(r.at))) return true;
  return false;
}

export const live = derived(snapshot, (v) => v?.mode === 'live');

const ULID_ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';
export function newActionId(): string {
  const bytes = new Uint8Array(16);
  const now = BigInt(Date.now());
  for (let i = 5; i >= 0; i--) bytes[i] = Number((now >> BigInt((5 - i) * 8)) & 0xffn);
  crypto.getRandomValues(bytes.subarray(6));
  const timeChars: string[] = [];
  let t = now;
  for (let i = 9; i >= 0; i--) {
    timeChars[i] = ULID_ALPHABET[Number(t & 31n)];
    t >>= 5n;
  }
  let bits = 0n;
  for (let i = 6; i < 16; i++) bits = (bits << 8n) | BigInt(bytes[i]);
  const randChars: string[] = [];
  for (let i = 15; i >= 0; i--) {
    randChars[i] = ULID_ALPHABET[Number(bits & 31n)];
    bits >>= 5n;
  }
  return timeChars.join('') + randChars.join('');
}

async function fetchJson<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, { cache: 'no-store', ...init });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json() as Promise<T>;
}

function mergeMessages(existing: Message[], incoming: Message[]): Message[] {
  const byId = new Map<string, Message>();
  for (const m of existing) byId.set(m.id, m);
  for (const m of incoming) byId.set(m.id, m);
  return [...byId.values()];
}

function reconcileSent(roomId: string, page: Messages, items: Message[]) {
  const list = get(sentByRoom)[roomId];
  if (!list?.length) return;
  const receipts = new Map((page.receipts ?? []).map((r) => [r.id, r]));
  const latestUserTexts = items.filter((m) => m.role === 'user').slice(-12);
  let changed = false;
  const next: SentItem[] = [];
  for (const item of list) {
    const itemMs = Date.parse(item.at);
    const trimmed = item.text.trim();
    const matchedInLog = latestUserTexts.some((m) => {
      if (m.markdown.trim() !== trimmed) return false;
      const mMs = Date.parse(m.at);
      return Number.isNaN(itemMs) || Number.isNaN(mMs) || mMs >= itemMs - 15_000;
    });
    if (matchedInLog) {
      changed = true;
      continue;
    }
    const rec = receipts.get(item.actionId);
    if (rec && (rec.status === 'delivered' || rec.status === 'failed' || rec.status === 'queued')) {
      if (item.status !== rec.status) {
        changed = true;
        next.push({ ...item, status: rec.status, reason: rec.status === 'failed' ? 'Agent could not accept this message.' : undefined });
        continue;
      }
    }
    next.push(item);
  }
  if (changed) {
    sentByRoom.update((all) => ({ ...all, [roomId]: next }));
  }
}

export async function loadSnapshot(): Promise<Snapshot | null> {
  try {
    const snap = await fetchJson<Snapshot>('/api/v1/snapshot');
    snapshot.set(snap);
    if (snap.usage) hostUsage.set(snap.usage);
    health.set('ready');
    return snap;
  } catch {
    if (get(snapshot)) health.set('stale');
    else health.set('unavailable');
    return null;
  }
}

export async function loadUsage(): Promise<HostUsage | null> {
  try {
    const u = await fetchJson<HostUsage>('/api/v1/usage');
    hostUsage.set(u);
    return u;
  } catch {
    return null;
  }
}

export async function loadProject(projectId: string): Promise<ProjectDetail | null> {
  if (!projectId) return null;
  try {
    const detail = await fetchJson<ProjectDetail>(`/api/v1/projects/${encodeURIComponent(projectId)}`);
    projects.update((all) => ({ ...all, [projectId]: detail }));
    return detail;
  } catch {
    return null;
  }
}

export async function loadNote(projectId: string, notePath: string): Promise<Note | null> {
  try {
    const encoded = notePath.split('/').map(encodeURIComponent).join('/');
    return await fetchJson<Note>(`/api/v1/projects/${encodeURIComponent(projectId)}/notes/${encoded}`);
  } catch {
    return null;
  }
}

export async function loadDiffs(projectId: string): Promise<RepoDiff[]> {
  try {
    const list = await fetchJson<RepoDiff[]>(`/api/v1/projects/${encodeURIComponent(projectId)}/diffs`);
    diffsByProject.update((all) => ({ ...all, [projectId]: list }));
    return list;
  } catch {
    return [];
  }
}

export async function openConversation(convId: string, limit = 30): Promise<Room | null> {
  if (!convId) return null;
  try {
    const page = await fetchJson<Messages>(`/api/v1/conversations/${encodeURIComponent(convId)}/messages?limit=${limit}`);
    const room: Room = { page, items: page.messages ?? [], before: page.beforeCursor, after: page.afterCursor };
    rooms.update((all) => ({ ...all, [convId]: room }));
    reconcileSent(convId, page, room.items);
    return room;
  } catch {
    return null;
  }
}

export async function refreshConversation(convId: string): Promise<Room | null> {
  const existing = get(rooms)[convId];
  if (!existing?.after) return openConversation(convId);
  try {
    const page = await fetchJson<Messages>(`/api/v1/conversations/${encodeURIComponent(convId)}/messages?after=${encodeURIComponent(existing.after)}`);
    const items = page.messages?.length ? mergeMessages(existing.items, page.messages) : existing.items;
    const room: Room = {
      page: { ...page, messages: items },
      items,
      before: existing.before,
      after: page.afterCursor ?? existing.after,
    };
    rooms.update((all) => ({ ...all, [convId]: room }));
    reconcileSent(convId, page, items);
    return room;
  } catch {
    return null;
  }
}

export async function loadEarlier(convId: string, limit = 30): Promise<number> {
  const existing = get(rooms)[convId];
  if (!existing?.before) return 0;
  try {
    const page = await fetchJson<Messages>(`/api/v1/conversations/${encodeURIComponent(convId)}/messages?before=${encodeURIComponent(existing.before)}&limit=${limit}`);
    const added = page.messages ?? [];
    if (!added.length) {
      rooms.update((all) => ({ ...all, [convId]: { ...existing, before: undefined } }));
      return 0;
    }
    const items = mergeMessages(added, existing.items);
    rooms.update((all) => ({
      ...all,
      [convId]: { ...existing, items, before: page.beforeCursor },
    }));
    return added.length;
  } catch {
    return 0;
  }
}

export async function searchConversations(query: string): Promise<SearchResponse> {
  return fetchJson<SearchResponse>(`/api/v1/search?q=${encodeURIComponent(query)}`);
}

export async function sendMessage(convId: string, text: string, steer = false, existingActionId?: string): Promise<SentItem> {
  const actionId = existingActionId ?? newActionId();
  const at = new Date().toISOString();
  const optimistic: SentItem = { actionId, text, steer, status: 'sending', at };

  sentByRoom.update((all) => {
    const prev = (all[convId] ?? []).filter((x) => x.actionId !== actionId);
    return { ...all, [convId]: [...prev, optimistic] };
  });

  try {
    const res = await fetch(`/api/v1/conversations/${encodeURIComponent(convId)}/messages`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Cockpit-Action': 'chat.send',
        'Idempotency-Key': actionId,
      },
      body: JSON.stringify({ text, steer }),
    });
    let data: ChatWriteResponse = {};
    try { data = (await res.json()) as ChatWriteResponse; } catch { /* ignore */ }

    if (res.ok || data.delivery === 'queued' || data.delivery === 'delivered') {
      const status = data.delivery ?? 'queued';
      const updated: SentItem = { actionId, text, steer, status, at, reason: data.error?.message };
      sentByRoom.update((all) => ({
        ...all,
        [convId]: (all[convId] ?? []).map((x) => (x.actionId === actionId ? updated : x)),
      }));
      answeredByRoom.update((all) => ({ ...all, [convId]: { at, actionId } }));
      void refreshConversation(convId);
      void loadSnapshot();
      return updated;
    }

    const failed: SentItem = {
      actionId,
      text,
      steer,
      status: data.delivery === 'uncertain' ? 'uncertain' : 'failed',
      reason: data.error?.message ?? `Could not send (HTTP ${res.status}).`,
      at,
      retryable: res.status >= 500 || res.status === 408 || res.status === 429,
    };
    sentByRoom.update((all) => ({
      ...all,
      [convId]: (all[convId] ?? []).map((x) => (x.actionId === actionId ? failed : x)),
    }));
    return failed;
  } catch {
    const failed: SentItem = {
      actionId,
      text,
      steer,
      status: 'failed',
      reason: 'Offline or network interrupted. Tap Retry when back online.',
      at,
      retryable: true,
    };
    sentByRoom.update((all) => ({
      ...all,
      [convId]: (all[convId] ?? []).map((x) => (x.actionId === actionId ? failed : x)),
    }));
    return failed;
  }
}

export function discardSent(convId: string, actionId: string) {
  sentByRoom.update((all) => ({
    ...all,
    [convId]: (all[convId] ?? []).filter((x) => x.actionId !== actionId),
  }));
}

async function postAction(url: string, action: string, body: Record<string, unknown>): Promise<{ ok: boolean; message: string; response?: ActionWriteResponse }> {
  const actionId = newActionId();
  try {
    const res = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Cockpit-Action': action,
        'Idempotency-Key': actionId,
      },
      body: JSON.stringify(body),
    });
    let data: ActionWriteResponse = {};
    try { data = (await res.json()) as ActionWriteResponse; } catch { /* ignore */ }
    if (res.ok) {
      void loadSnapshot();
      return { ok: true, message: 'Done', response: data };
    }
    return { ok: false, message: data.error?.message ?? `Request failed (HTTP ${res.status}).`, response: data };
  } catch {
    return { ok: false, message: 'Network error. Check your connection.' };
  }
}

export async function createTask(projectId: string, slug: string, brief: string, model?: string) {
  const res = await postAction(`/api/v1/projects/${encodeURIComponent(projectId)}/tasks`, 'task.new', model ? { slug, brief, model } : { slug, brief });
  if (res.ok) void loadProject(projectId);
  return res;
}

export async function closeTask(projectId: string, taskId: string) {
  const res = await postAction(`/api/v1/projects/${encodeURIComponent(projectId)}/tasks/${encodeURIComponent(taskId)}/close`, 'task.close', {});
  if (res.ok) void loadProject(projectId);
  return res;
}

export async function restartTask(projectId: string, taskId: string) {
  const res = await postAction(`/api/v1/projects/${encodeURIComponent(projectId)}/tasks/${encodeURIComponent(taskId)}/restart`, 'task.restart', {});
  if (res.ok) void loadProject(projectId);
  return res;
}

export async function restartProject(projectId: string) {
  return postAction(`/api/v1/projects/${encodeURIComponent(projectId)}/restart`, 'project.restart', {});
}

export async function openProject(projectId: string) {
  return postAction(`/api/v1/projects/${encodeURIComponent(projectId)}/open`, 'project.open', {});
}

export async function createScratch(brief: string, slug?: string) {
  return postAction('/api/v1/scratch', 'scratch.new', slug ? { slug, brief } : { brief });
}

let eventSource: EventSource | null = null;
let activeRoomGetter: () => string = () => '';
let staleTimer: ReturnType<typeof setTimeout> | undefined;
let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
let reconnectBackoff = 1000;
let stopped = false;

function clearTimers() {
  if (staleTimer) { clearTimeout(staleTimer); staleTimer = undefined; }
  if (reconnectTimer) { clearTimeout(reconnectTimer); reconnectTimer = undefined; }
}

function closeStream() {
  if (eventSource) {
    eventSource.close();
    eventSource = null;
  }
  sseConnected.set(false);
}

function openStream() {
  if (stopped) return;
  if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
  closeStream();
  clearTimeout(reconnectTimer);
  reconnectTimer = undefined;

  const es = new EventSource('/api/v1/events');
  eventSource = es;

  es.onopen = () => {
    if (eventSource !== es) return;
    reconnectBackoff = 1000;
    if (staleTimer) { clearTimeout(staleTimer); staleTimer = undefined; }
    sseConnected.set(true);
    health.set('ready');
  };

  es.onerror = () => {
    if (eventSource !== es || stopped) return;
    sseConnected.set(false);
    // Never flash "Connection paused" while backgrounded or during brief iOS wake reconnects.
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
      closeStream();
      return;
    }
    if (!staleTimer && get(snapshot)) {
      const delay = typeof navigator !== 'undefined' && navigator.onLine === false ? 500 : 5000;
      staleTimer = setTimeout(() => {
        staleTimer = undefined;
        if (!get(sseConnected) && get(snapshot) && document.visibilityState !== 'hidden') {
          health.set('stale');
        }
      }, delay);
    }
    // iOS Safari often moves a background-killed EventSource straight to CLOSED and stops retrying.
    if (es.readyState === EventSource.CLOSED) {
      closeStream();
      const wait = reconnectBackoff;
      reconnectBackoff = Math.min(8000, reconnectBackoff * 2);
      reconnectTimer = setTimeout(() => {
        reconnectTimer = undefined;
        openStream();
      }, wait);
    }
  };

  es.addEventListener('resource.changed', () => {
    void loadSnapshot();
    const active = activeRoomGetter();
    if (active) {
      const { projectId } = splitConvId(active);
      if (get(projects)[projectId]) void loadProject(projectId);
    }
  });

  es.addEventListener('chat.appended', (evt) => {
    try {
      const hint = JSON.parse((evt as MessageEvent).data) as EventHint;
      if (hint?.id && (hint.id === activeRoomGetter() || get(rooms)[hint.id])) {
        void refreshConversation(hint.id);
      }
      void loadSnapshot();
    } catch { /* ignore */ }
  });
}

export function resumeConnection() {
  if (stopped) return;
  reconnectBackoff = 1000;
  if (staleTimer) { clearTimeout(staleTimer); staleTimer = undefined; }
  if (!eventSource || eventSource.readyState === EventSource.CLOSED || !get(sseConnected)) {
    openStream();
  }
  void loadSnapshot();
  const active = activeRoomGetter();
  if (active) {
    void refreshConversation(active);
    const { projectId } = splitConvId(active);
    if (get(projects)[projectId]) void loadProject(projectId);
  }
}

export function connectEvents(getActiveRoom: () => string) {
  activeRoomGetter = getActiveRoom;
  stopped = false;
  openStream();

  const onVisibility = () => {
    if (document.visibilityState === 'hidden') {
      // Cleanly suspend on iOS screen lock so Safari never fires an error banner when waking up.
      clearTimers();
      closeStream();
    } else {
      resumeConnection();
    }
  };
  const onPageHide = () => {
    clearTimers();
    closeStream();
  };
  const onWake = () => {
    if (document.visibilityState !== 'hidden') resumeConnection();
  };

  document.addEventListener('visibilitychange', onVisibility);
  window.addEventListener('pagehide', onPageHide);
  window.addEventListener('pageshow', onWake);
  window.addEventListener('online', onWake);

  return () => {
    stopped = true;
    clearTimers();
    closeStream();
    document.removeEventListener('visibilitychange', onVisibility);
    window.removeEventListener('pagehide', onPageHide);
    window.removeEventListener('pageshow', onWake);
    window.removeEventListener('online', onWake);
  };
}
