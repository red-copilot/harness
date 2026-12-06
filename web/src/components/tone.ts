const GOOD = new Set(["succeeded", "met", "confirmed", "done", "active", "ok", "true", "completed", "concluded", "valid"]);
const BAD = new Set(["failed", "timed_out", "interrupted", "dismissed", "error", "false"]);
const WARN = new Set(["cancelled", "stagnated", "abandoned", "consumed", "queued", "open", "released", "stopped", "superseded"]);

export type Tone = "good" | "bad" | "warn" | "accent" | "plain";

export function toneFor(value: string): Tone {
  const normalized = value.toLowerCase();
  if (GOOD.has(normalized)) return "good";
  if (BAD.has(normalized)) return "bad";
  if (WARN.has(normalized)) return "warn";
  if (normalized === "running" || normalized === "verifying" || normalized === "provisioning" || normalized === "claimed") {
    return "accent";
  }
  return "plain";
}
