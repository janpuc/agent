import { derived, get, writable } from 'svelte/store';
import type { EventHint, Message, Messages, ProjectDetail, Snapshot } from './types';

export type ConversationSource = 'loading' | 'ready' | 'unavailable' | 'missing-turn';

type Room = { page: Messages; items: Message[]; before?: string; after?: string };
export const snapshot = writable<Snapshot>();
export const projects = writable<Record<string, ProjectDetail>>({});
export const rooms = writable<Record<string, Room>>({});
export const health = writable<'loading' | 'ready' | 'stale' | 'unavailable' | 'pairing'>('loading');
export const pairingRequired = writable(false);
// Set when a paired page loses its device, so pairing can say why it is back.
export const revoked = writable(false);
// The project, its own conversation and the task conversation the screens open by default.
// Fixtures pin the synthetic workbench, live mode follows the snapshot and the route.
export type Focus = { project: string; main: string; task: string };
export const fixtureFocus: Focus = { project: 'workbench', main: 'wb-main', task: 'wb-t12' };
export const focus = writable<Focus>(fixtureFocus);
export const live = derived(snapshot, value => value?.mode === 'live');

async function handleResponse(response: Response): Promise<Response> {
  if (response.status === 401) {
    if (get(snapshot)) revoked.set(true);
    pairingRequired.set(true);
    health.set('pairing');
    throw new Error('pairing_required');
  }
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

export async function pairDevice(code: string): Promise<boolean> {
  try {
    const res = await fetch('/api/v1/pair', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', 'X-Cockpit-Action': 'pair'},
      body: JSON.stringify({code, label: 'Browser'})
    });
    if (!res.ok) return false;
    revoked.set(false);
    pairingRequired.set(false);
    return true;
  } catch { return false; }
}
export function refreshProject(id: string) {
  return read<ProjectDetail>('projects/' + encodeURIComponent(id)).then(project => {
    projects.update(old => ({ ...old, [id]: project }));
  });
}

export async function refreshRoom(id: string, direction?: 'before' | 'after') {
  const current = get(rooms)[id];
  const cursor = direction === 'before' ? current?.before : current?.after;
  if (direction && !cursor) return;
  // Exact source links are supported throughout the bounded fixture workspace.
  const query = '?' + new URLSearchParams(direction ? { limit: '6', [direction]: cursor! } : { limit: '6' });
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
      ...projectIds.map(refreshProject)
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
      if (connected || interrupted) reset();
      else health.set('ready');
      connected = true;
    };
    stream.onerror = fail;
    stream.addEventListener('reset', reset);
    // The device was revoked while the page was open: drop the data and show pairing.
    stream.addEventListener('revoked', () => {
      stopped = true;
      stream?.close();
      rooms.set({});
      projects.set({});
      revoked.set(true);
      pairingRequired.set(true);
      health.set('pairing');
    });
    stream.addEventListener('resource.changed', reset);
    stream.addEventListener('chat.appended', event => {
      try {
        const hint = JSON.parse(event.data) as EventHint;
        if (typeof hint.id === 'string' && Object.hasOwn(get(rooms), hint.id)) {
          void refreshRoom(hint.id, 'after').catch(fail);
        }
      } catch { /* Unknown event payloads are ignorable hints. */ }
    });
  }).catch(fail);
  return { stop: () => { stopped = true; stream?.close(); }, first };
}
