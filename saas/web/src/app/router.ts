export type RunTab = "overview" | "graph" | "board" | "evidence" | "timeline" | "report";

export const RUN_TABS: RunTab[] = [
  "overview",
  "graph",
  "board",
  "evidence",
  "timeline",
  "report",
];

export interface Route {
  name:
    | "dashboard"
    | "runs"
    | "run"
    | "new"
    | "targets"
    | "settings"
    | "not-found";
  runId?: string;
  tab?: RunTab;
  query: Record<string, string>;
}

export interface HashLocation {
  path: string;
  query: Record<string, string>;
}

export function parseHash(hash: string): HashLocation {
  const raw = hash.startsWith("#") ? hash.slice(1) : hash;
  const [pathPart, queryPart = ""] = raw.split("?", 2);
  const path = pathPart || "/";
  const query: Record<string, string> = {};
  for (const pair of queryPart.split("&")) {
    if (!pair) continue;
    const [key, value = ""] = pair.split("=", 2);
    if (key) {
      try {
        query[decodeURIComponent(key)] = decodeURIComponent(value.replace(/\+/g, " "));
      } catch {
        // Ignore malformed query encoding instead of crashing the shell.
      }
    }
  }
  return { path, query };
}

export function buildHash(path: string, query: Record<string, string> = {}): string {
  const entries = Object.entries(query).filter(([, value]) => value !== "");
  if (entries.length === 0) return `#${path}`;
  const encoded = entries
    .map(
      ([key, value]) =>
        `${encodeURIComponent(key)}=${encodeURIComponent(value)}`,
    )
    .join("&");
  return `#${path}?${encoded}`;
}

export function parseRoute(hash: string): Route {
  const { path, query } = parseHash(hash);
  const segments = path.split("/").filter(Boolean).map((part) => {
    try {
      return decodeURIComponent(part);
    } catch {
      return part;
    }
  });
  if (segments.length === 0) return { name: "dashboard", query };
  if (segments[0] === "runs") {
    if (segments.length === 1) return { name: "runs", query };
    const runId = segments[1];
    const tab = (RUN_TABS as string[]).includes(segments[2] ?? "")
      ? (segments[2] as RunTab)
      : "overview";
    return { name: "run", runId, tab, query };
  }
  if (segments[0] === "new") return { name: "new", query };
  if (segments[0] === "targets") return { name: "targets", query };
  if (segments[0] === "settings") return { name: "settings", query };
  return { name: "not-found", query };
}

export function navigate(path: string, query: Record<string, string> = {}): void {
  window.location.hash = buildHash(path, query);
}

export function runHash(
  runId: string,
  tab: RunTab = "overview",
  query: Record<string, string> = {},
): string {
  return buildHash(`/runs/${runId}/${tab}`, query);
}
