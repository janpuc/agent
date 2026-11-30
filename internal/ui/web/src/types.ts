// Read model and live write types from ../api/openapi.yaml. Timestamps are UTC RFC 3339.
export type Status = "working" | "idle" | "waiting" | "blocked" | "stopped" | "unknown" | "closing" | "closed";
export type AttentionKind = "blocker" | "decision" | "ready";
export type Capabilities = { read: boolean; write: boolean; terminalSnapshot: boolean; terminalControl: boolean };
export type Project = { id: string; title: string; status: Status; summary: string; conversationId?: string; lastActivityAt?: string };
export type Attention = { id: string; kind: AttentionKind; label: string; title: string; subtitle: string; at: string; projectId: string; conversationId: string; messageId: string };
export type TimelineItem = { id: string; at: string; title: string; subtitle: string; kind?: AttentionKind; label?: string; sourceId?: string };
export type Today = { baselineAt: string; changes: Array<TimelineItem>; upcoming: Array<TimelineItem>; completed: Array<TimelineItem>; coverage: string };
export type Snapshot = { mode: "fixtures" | "live"; capabilities: Capabilities; observedAt: string; eventCursor: string; timeZone: string; projects: Array<Project>; attention: Array<Attention>; today: Today; notifications: Array<Attention> };
export type Task = { id: string; title: string; status: Status; column: "working" | "needs-you" | "closing" | "closed"; summary: string; conversationId?: string };
export type Request = { id: string; kind: string; status: string; title: string; summary: string; at: string };
export type Note = { id: string; title: string; markdown: string };
export type File = { id: string; path: string; content: string };
export type DiffLine = { number: number; kind: "context" | "add" | "remove"; text: string };
export type DiffFile = { path: string; added: number; removed: number; lines: Array<DiffLine> };
export type Diff = { id: string; title: string; turn: number; revision: string; at: string; passed: number; suites: number; coverage: string; repo: { title: string; branch: string; ahead: number; summary: string }; files: Array<DiffFile> };
export type Pool = { name: string; usedPercent: number; window: string; resetsAt: string; stale?: boolean; observedAt?: string };
export type HostUsage = { observedAt: string; stale: boolean; pools: Array<Pool> };
export type Usage = { observedAt: string; contextPercent?: number; stale?: boolean; generation: number; rotationDue: boolean; pools: Array<Pool> };
export type Terminal = { sessionId: string; conversationId: string; capturedAt: string; input: false; lines: Array<{ kind: "prompt" | "muted" | "pass" | "text"; text: string }> };
export type ProjectDetail = { project: Project; observedAt: string; taskLimit: number; openTasks: number; tasks: Array<Task>; requests: Array<Request>; notes: Array<Note>; files: Array<File>; diffs: Array<Diff>; schedules: Array<TimelineItem>; usage?: Usage; terminal?: Terminal };
export type Receipt = { id: string; status: "queued" | "delivered" | "observed" | "failed" | "refused" | "uncertain"; at: string; label: string; messageId?: string; steer?: boolean };
export type Evidence = { title: string; passed: number; files: Array<string>; durationMs: number; diffId: string; thinking: string; subagents: string; usage: { model: string; inputTokens: number; outputTokens: number } };
export type Decision = { title: string; status: string; consequence: string; action: string; source: string; conversationId: string; messageId: string };
export type Message = { id: string; at: string; role: "user" | "assistant" | "system"; markdown: string; heading?: string; surface?: "terminal"; attachment?: { name: string; kind: "status-strip" }; evidence?: Evidence; decision?: Decision; relatedTaskId?: string; note?: { title: string; body: string } };
export type Messages = { id: string; projectId: string; title: string; status: Status; identity: { generation: number } | { taskId: string }; revision: string; model?: string; rotationDue?: boolean; firstUnreadId?: string; receipts?: Array<Receipt>; messages: Array<Message>; eventCursor: string; beforeCursor?: string; afterCursor?: string };
export type EventHint = { kind: string; id: string; revision: string };
export type DeliveryState = "sending" | "queued" | "delivered" | "failed" | "uncertain";
export type ChatWriteResponse = {
  receipt?: { actionId: string; op: string; outcome: string; code?: string; fields?: Record<string, unknown> };
  replayed?: boolean;
  delivery?: "queued" | "delivered" | "failed" | "uncertain";
  error?: { code: string; message: string };
};
export type SentItem = {
  actionId: string;
  text: string;
  steer: boolean;
  status: DeliveryState;
  reason?: string;
  at: string;
  retryable?: boolean;
};
export type SearchHit = {
  conversationId: string;
  projectId: string;
  taskId?: string;
  label: string;
  messageId: string;
  at: string;
  heading?: string;
  snippet: string;
};
export type SearchResponse = {
  query: string;
  hits: Array<SearchHit>;
  partial: boolean;
};
