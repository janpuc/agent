export type Status = "working" | "idle" | "waiting" | "blocked" | "stopped" | "unknown" | "closing" | "closed";
export type AttentionKind = "blocker" | "decision" | "ready";
export type Capabilities = { read: boolean; write: boolean; actions?: boolean; terminalSnapshot: boolean; terminalControl: boolean };

export type LiveStatus = {
  state: "idle" | "working";
  phase: "idle" | "thinking" | "tool" | "responding";
  startedAt?: string;
  updatedAt?: string;
  activeTools?: string[];
  steps?: number;
  recentTools?: string[];
  model?: string;
  contextPercent?: number;
};

export type OpenTaskBrief = {
  id: string;
  title: string;
  status: Status;
  conversationId: string;
  live?: LiveStatus;
};

export type Project = {
  id: string;
  title: string;
  status: Status;
  summary: string;
  conversationId?: string;
  lastActivityAt?: string;
  model?: string;
  openTasks?: number;
  needsCount?: number;
  live?: LiveStatus;
  tasks?: OpenTaskBrief[];
};

export type Attention = {
  id: string;
  kind: AttentionKind;
  label: string;
  title: string;
  subtitle: string;
  at: string;
  projectId: string;
  conversationId: string;
  messageId: string;
};

export type TimelineItem = {
  id: string;
  at: string;
  title: string;
  subtitle: string;
  kind?: AttentionKind;
  label?: string;
  sourceId?: string;
};

export type Today = {
  baselineAt: string;
  changes: TimelineItem[];
  upcoming: TimelineItem[];
  completed: TimelineItem[];
  coverage: string;
};

export type Pool = {
  name: string;
  usedPercent: number;
  window: string;
  resetsAt: string;
  stale?: boolean;
  observedAt?: string;
};

export type HostUsage = {
  observedAt: string;
  stale: boolean;
  pools: Pool[];
};

export type Usage = {
  observedAt: string;
  contextPercent?: number;
  stale?: boolean;
  generation: number;
  rotationDue: boolean;
  pools: Pool[];
};

export type Snapshot = {
  mode: "fixtures" | "live";
  capabilities: Capabilities;
  observedAt: string;
  eventCursor: string;
  timeZone: string;
  projects: Project[];
  attention: Attention[];
  today: Today;
  notifications: Attention[];
  usage?: HostUsage;
};

export type Task = {
  id: string;
  title: string;
  status: Status;
  column: "working" | "needs-you" | "closing" | "closed";
  summary: string;
  conversationId?: string;
  model?: string;
  live?: LiveStatus;
};

export type MemberSummary = {
  name: string;
  branch: string;
  dirty: boolean;
  ahead?: number;
};

export type Request = {
  id: string;
  kind: string;
  status: string;
  title: string;
  summary: string;
  at: string;
};

export type Note = {
  id: string;
  title: string;
  name?: string;
  markdown: string;
};

export type DiffLine = {
  number: number;
  kind: "context" | "add" | "remove";
  text: string;
};

export type DiffFile = {
  path: string;
  added: number;
  removed: number;
  lines: DiffLine[];
};

export type RepoDiff = {
  id: string;
  title: string;
  branch: string;
  summary: string;
  files: DiffFile[];
};

export type ProjectDetail = {
  project: Project;
  observedAt: string;
  taskLimit: number;
  openTasks: number;
  tasks: Task[];
  requests: Request[];
  notes: Note[];
  members?: MemberSummary[];
  schedules: TimelineItem[];
  usage?: Usage;
};

export type Receipt = {
  id: string;
  status: "queued" | "delivered" | "observed" | "failed" | "refused" | "uncertain";
  at: string;
  label: string;
  messageId?: string;
  steer?: boolean;
};

export type ToolStep = {
  name: string;
  count: number;
};

export type Message = {
  id: string;
  at: string;
  role: "user" | "assistant" | "system";
  markdown: string;
  heading?: string;
  tools?: ToolStep[];
};

export type Messages = {
  id: string;
  projectId: string;
  title: string;
  status: Status;
  identity: { generation: number } | { taskId: string };
  revision: string;
  model?: string;
  rotationDue?: boolean;
  firstUnreadId?: string;
  receipts?: Receipt[];
  live?: LiveStatus;
  messages: Message[];
  eventCursor: string;
  beforeCursor?: string;
  afterCursor?: string;
};

export type EventHint = { kind: string; id: string; revision: string };
export type DeliveryState = "sending" | "queued" | "delivered" | "failed" | "uncertain";

export type ChatWriteResponse = {
  receipt?: { actionId: string; op: string; outcome: string; code?: string; fields?: Record<string, unknown> };
  replayed?: boolean;
  delivery?: "queued" | "delivered" | "failed" | "uncertain";
  error?: { code: string; message: string };
};

export type ActionWriteResponse = {
  receipt?: { actionId: string; op: string; outcome: string; code?: string; fields?: Record<string, unknown> };
  replayed?: boolean;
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
  hits: SearchHit[];
  partial: boolean;
};
