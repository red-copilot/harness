import { useEffect, useState } from "react";
import type { RunTab } from "../i18n";

export const RUN_TABS: RunTab[] = ["overview", "graph", "board", "evidence", "timeline", "report"];

export type Route =
  | { name: "dashboard"; query: Record<string, string> }
  | { name: "runs"; query: Record<string, string> }
  | { name: "run"; runId: string; tab: RunTab; query: Record<string, string> }
  | { name: "notfound"; path: string; query: Record<string, string> };

function parseQuery(raw: string): Record<string, string> {
  const query: Record<string, string> = {};
  if (!raw) return query;
  for (const [key, value] of new URLSearchParams(raw)) {
    query[key] = value;
  }
  return query;
}

export function parseHash(hash: string): Route {
  const raw = hash.replace(/^#/, "");
  const [pathPart, queryPart = ""] = raw.split("?");
  const query = parseQuery(queryPart);
  const segments = pathPart
    .split("/")
    .filter(Boolean)
    .map((segment) => decodeURIComponent(segment));

  if (segments.length === 0) {
    return { name: "dashboard", query };
  }
  if (segments[0] === "runs") {
    if (segments.length === 1) {
      return { name: "runs", query };
    }
    const tabRaw = segments[2] ?? "graph";
    const tab = (RUN_TABS as string[]).includes(tabRaw) ? (tabRaw as RunTab) : "graph";
    return { name: "run", runId: segments[1], tab, query };
  }
  return { name: "notfound", path: pathPart || "/", query };
}

function queryString(query: Record<string, string>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== "") params.set(key, value);
  }
  const encoded = params.toString();
  return encoded ? `?${encoded}` : "";
}

export function buildHash(route: Route): string {
  switch (route.name) {
    case "dashboard":
      return `#/${queryString(route.query)}`;
    case "runs":
      return `#/runs${queryString(route.query)}`;
    case "run":
      return `#/runs/${encodeURIComponent(route.runId)}/${route.tab}${queryString(route.query)}`;
    case "notfound":
      return `#${route.path}${queryString(route.query)}`;
  }
}

export function runHash(runId: string, tab: RunTab, query: Record<string, string> = {}): string {
  return buildHash({ name: "run", runId, tab, query });
}

export function navigate(hash: string): void {
  window.location.hash = hash.replace(/^#/, "");
}

export function useHashRoute(): Route {
  const [route, setRoute] = useState<Route>(() => parseHash(window.location.hash));
  useEffect(() => {
    const onChange = () => setRoute(parseHash(window.location.hash));
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return route;
}
