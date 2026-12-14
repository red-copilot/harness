export function shortId(value: string, limit = 18): string {
  if (!value) return "—";
  if (value.length <= limit) return value;
  return `${value.slice(0, Math.floor(limit / 2))}…${value.slice(-Math.floor(limit / 2 - 1))}`;
}

export function formatDateTime(value?: string | null): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString("zh-CN", { hour12: false });
}

export function formatDuration(
  start?: string | null,
  end?: string | null,
): string {
  if (!start) return "—";
  const begin = new Date(start).getTime();
  const finish = end ? new Date(end).getTime() : Date.now();
  if (Number.isNaN(begin) || Number.isNaN(finish)) return "—";
  const seconds = Math.max(0, Math.round((finish - begin) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (minutes < 60) return `${minutes}m ${rest}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${minutes % 60}m`;
}

export function formatBytes(size: number): string {
  if (!Number.isFinite(size) || size <= 0) return "0 B";
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`;
}

export function toneForState(value?: string): "ok" | "bad" | "warn" | "info" | "accent" | "" {
  switch (value) {
    case "succeeded":
    case "met":
    case "done":
    case "concluded":
    case "confirmed":
    case "terminal-ok":
      return "ok";
    case "failed":
    case "timed_out":
    case "stagnated":
    case "abandoned":
    case "cancelled":
    case "interrupted":
    case "dismissed":
      return "bad";
    case "running":
    case "claimed":
    case "verifying":
    case "provisioning":
    case "candidate":
      return "warn";
    case "queued":
    case "open":
    case "active":
      return "info";
    default:
      return "";
  }
}

export function describePayload(payload: unknown): string {
  if (payload == null) return "";
  if (typeof payload === "string") {
    try {
      return describePayload(JSON.parse(payload));
    } catch {
      return payload;
    }
  }
  if (typeof payload === "object") {
    const record = payload as Record<string, unknown>;
    if (typeof record.description === "string") return record.description;
    if (typeof record.claim_id === "string") return `claim ${record.claim_id}`;
    return JSON.stringify(payload);
  }
  return String(payload);
}

export function formatJson(value: unknown): string {
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}
