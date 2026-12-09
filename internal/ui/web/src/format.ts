const TZ = 'Europe/Warsaw';

const timeFmt = new Intl.DateTimeFormat('en-GB', { timeZone: TZ, hour: '2-digit', minute: '2-digit', hour12: false });
const dayKeyFmt = new Intl.DateTimeFormat('en-CA', { timeZone: TZ, year: 'numeric', month: '2-digit', day: '2-digit' });
const dayLabelFmt = new Intl.DateTimeFormat('en-GB', { timeZone: TZ, weekday: 'short', day: 'numeric', month: 'short' });
const fullDateFmt = new Intl.DateTimeFormat('en-GB', { timeZone: TZ, weekday: 'long', day: 'numeric', month: 'long' });
const resetFmt = new Intl.DateTimeFormat('en-GB', { timeZone: TZ, weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false });

export function formatClock(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return timeFmt.format(d);
}

export function dayKey(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return dayKeyFmt.format(d);
}

export function dayDividerLabel(iso: string, now = new Date()): string {
  const key = dayKey(iso);
  if (!key) return '';
  const todayKey = dayKeyFmt.format(now);
  if (key === todayKey) return 'Today';
  const yest = new Date(now.getTime() - 86_400_000);
  if (key === dayKeyFmt.format(yest)) return 'Yesterday';
  return dayLabelFmt.format(new Date(iso));
}

export function formatTodayHeading(now = new Date()): string {
  return fullDateFmt.format(now);
}

export function formatRelative(iso?: string, now = Date.now()): string {
  if (!iso) return '';
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return '';
  const diffSec = Math.max(0, Math.floor((now - ms) / 1000));
  if (diffSec < 45) return 'now';
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h`;
  const days = Math.floor(hrs / 24);
  if (days < 14) return `${days}d`;
  return dayLabelFmt.format(new Date(ms));
}

export function formatElapsed(iso?: string, now = Date.now()): string {
  if (!iso) return '';
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return '';
  const sec = Math.max(0, Math.floor((now - ms) / 1000));
  if (sec < 60) return `${sec}s`;
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${m}m ${s < 10 ? '0' : ''}${s}s`;
}

export function formatReset(iso?: string, now = Date.now()): string {
  if (!iso) return 'No reset reported';
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return '';
  const diffMin = Math.round((ms - now) / 60_000);
  if (diffMin <= 0) return 'Resets soon';
  if (diffMin < 60) return `Resets in ${diffMin}m`;
  const hrs = Math.floor(diffMin / 60);
  const rem = diffMin % 60;
  if (hrs < 24) return `Resets in ${hrs}h ${rem}m at ${timeFmt.format(new Date(ms))}`;
  return `Resets ${resetFmt.format(new Date(ms))}`;
}

export function shortModel(model?: string): string {
  if (!model) return '';
  const clean = model.replace(/:(off|minimal|low|medium|high|xhigh|max)$/i, '');
  const parts = clean.split('/');
  return parts[parts.length - 1] || clean;
}

export function splitConvId(id: string): { projectId: string; taskId?: string } {
  const idx = id.lastIndexOf('__');
  if (idx > 0) return { projectId: id.slice(0, idx), taskId: id.slice(idx + 2) };
  return { projectId: id };
}

export function livePhaseLabel(phase?: string, activeTools?: string[]): string {
  if (phase === 'tool' && activeTools?.length) {
    return `Running ${activeTools.join(', ')}`;
  }
  if (phase === 'responding') return 'Writing reply';
  if (phase === 'thinking') return 'Thinking';
  return 'Working';
}

export function cleanPreview(text?: string): string {
  if (!text) return '';
  return text
    .replace(/^\s*\*{0,2}Status\*{0,2}:\s*/i, '')
    .replace(/\s+/g, ' ')
    .trim();
}
