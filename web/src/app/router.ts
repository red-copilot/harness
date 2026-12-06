import { useEffect, useState } from "react";
import type { RunTab } from "../i18n";

export const RUN_TABS: RunTab[] = ["overview", "graph", "board", "evidence", "timeline", "report"];

export const PROJECT_TABS = ["overview", "facts", "intents", "graph", "events", "verify-export"] as const;
export type ProjectTab = (typeof PROJECT_TABS)[number];

export type Route =
  | { name: "dashboard"; query: Record<string, string> }
  | { name: "runs"; query: Record<string, string> }
  | { name: "run"; runId: string; tab: RunTab; query: Record<string, string> }
  | { name: "projects"; query: Record<string, string> }
  | { name: "project-create"; query: Record<string, string> }
  | { name: "project"; projectId: string; tab: ProjectTab; query: Record<string, string> }
  | { name: "targets"; query: Record<string, string> }
  | { name: "new"; query: Record<string, string> }
  | { name: "reports"; query: Record<string, string> }
  | { name: "settings"; query: Record<string, string> }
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
  if (segments[0] === "targets") {
    return { name: "targets", query };
  }
  if (segments[0] === "new") {
    return { name: "new", query };
  }
  if (segments[0] === "reports") {
    return { name: "reports", query };
  }
  if (segments[0] === "settings") {
    return { name: "settings", query };
  }
  if (segments[0] === "runs") {
    if (segments.length === 1) {
      return { name: "runs", query };
    }
    const tabRaw = segments[2] ?? "graph";
    const tab = (RUN_TABS as string[]).includes(tabRaw) ? (tabRaw as RunTab) : "graph";
    return { name: "run", runId: segments[1], tab, query };
  }
  if (segments[0] === "projects") {
    if (segments.length === 1) {
      return { name: "projects", query };
    }
    if (segments[1] === "new") {
      return { name: "project-create", query };
    }
    const tabRaw = segments[2] ?? "overview";
    const normalized = tabRaw === "verify" || tabRaw === "export" ? "verify-export" : tabRaw;
    const tab = (PROJECT_TABS as readonly string[]).includes(normalized)
      ? (normalized as ProjectTab)
      : "overview";
    return { name: "project", projectId: segments[1], tab, query };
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
    case "projects":
      return `#/projects${queryString(route.query)}`;
    case "project-create":
      return `#/projects/new${queryString(route.query)}`;
    case "project":
      return `#/projects/${encodeURIComponent(route.projectId)}/${route.tab}${queryString(route.query)}`;
    case "targets":
      return `#/targets${queryString(route.query)}`;
    case "new":
      return `#/new${queryString(route.query)}`;
    case "reports":
      return `#/reports${queryString(route.query)}`;
    case "settings":
      return `#/settings${queryString(route.query)}`;
    case "notfound":
      return `#${route.path}${queryString(route.query)}`;
  }
}

export function runHash(runId: string, tab: RunTab, query: Record<string, string> = {}): string {
  return buildHash({ name: "run", runId, tab, query });
}

export function projectHash(projectId: string, tab: ProjectTab, query: Record<string, string> = {}): string {
  return buildHash({ name: "project", projectId, tab, query });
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
