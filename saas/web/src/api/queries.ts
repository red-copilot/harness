import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import type {
  Artifact,
  AuditEntry,
  Board,
  Capacity,
  ChainStatus,
  Health,
  Preset,
  Provenance,
  RunDetail,
  RunEvent,
  RunGraph,
  RunSummary,
  SessionInfo,
  SummaryStats,
  Target,
  VerdictView,
} from "./types";

export interface EventPage {
  items: RunEvent[];
  has_more: boolean;
  next_after: number;
}

export function useHealth() {
  return useQuery({
    queryKey: ["health"],
    queryFn: () => api<Health>("/api/health"),
    staleTime: 10_000,
  });
}

export function useSession() {
  return useQuery({
    queryKey: ["session"],
    queryFn: () => api<SessionInfo>("/api/session"),
    staleTime: 60_000,
  });
}

export function useSummary() {
  return useQuery({
    queryKey: ["summary"],
    queryFn: () => api<SummaryStats>("/api/summary"),
    refetchInterval: 5_000,
  });
}

export function useCapacity() {
  return useQuery({
    queryKey: ["capacity"],
    queryFn: () => api<Capacity>("/api/capacity"),
    refetchInterval: 5_000,
  });
}

export function useAudit(limit = 100) {
  return useQuery({
    queryKey: ["audit", limit],
    queryFn: () => api<AuditEntry[]>(`/api/audit?limit=${limit}`),
  });
}

export function usePresets() {
  return useQuery({
    queryKey: ["presets"],
    queryFn: () => api<Preset[]>("/api/presets"),
    staleTime: 30_000,
  });
}

export function useTargets() {
  return useQuery({
    queryKey: ["targets"],
    queryFn: () => api<Target[]>("/api/targets"),
  });
}

export interface RunFilters {
  phase?: string;
  outcome?: string;
  target_id?: string;
  q?: string;
}

export function useRuns(filters: RunFilters = {}) {
  const params = new URLSearchParams();
  if (filters.phase) params.set("phase", filters.phase);
  if (filters.outcome) params.set("outcome", filters.outcome);
  if (filters.target_id) params.set("target_id", filters.target_id);
  if (filters.q) params.set("q", filters.q);
  const query = params.toString();
  return useQuery({
    queryKey: ["runs", query],
    queryFn: () =>
      api<RunSummary[]>(`/api/runs?limit=100${query ? `&${query}` : ""}`),
    refetchInterval: 4_000,
  });
}

export function useRun(runId: string | null) {
  return useQuery({
    queryKey: ["run", runId],
    queryFn: () => api<RunDetail>(`/api/runs/${runId}`),
    enabled: Boolean(runId),
    refetchInterval: (query) => {
      const data = query.state.data as RunDetail | undefined;
      return data && !data.live ? false : 3_000;
    },
  });
}

export function useRunGraph(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["graph", runId],
    queryFn: () => api<RunGraph>(`/api/runs/${runId}/graph`),
    enabled: Boolean(runId),
    refetchInterval: live ? 2_500 : false,
  });
}

export function useBoard(runId: string | null, enabled: boolean) {
  return useQuery({
    queryKey: ["board", runId],
    queryFn: () => api<Board>(`/api/runs/${runId}/board`),
    enabled: Boolean(runId) && enabled,
  });
}

export function useVerdict(runId: string | null) {
  return useQuery({
    queryKey: ["verdict", runId],
    queryFn: () =>
      api<{ run_id: string; verdict: VerdictView | null }>(`/api/runs/${runId}/verdict`),
    enabled: Boolean(runId),
  });
}

export function useProvenance(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["provenance", runId],
    queryFn: () => api<Provenance>(`/api/runs/${runId}/provenance`),
    enabled: Boolean(runId),
    refetchInterval: live ? 3_000 : false,
  });
}

export function useArtifacts(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["artifacts", runId],
    queryFn: () => api<Artifact[]>(`/api/runs/${runId}/artifacts`),
    enabled: Boolean(runId),
    refetchInterval: live ? 3_000 : false,
  });
}

export function useChain(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["chain", runId],
    queryFn: () => api<ChainStatus>(`/api/runs/${runId}/chain`),
    enabled: Boolean(runId),
    refetchInterval: live ? 5_000 : false,
  });
}

export function useEvents(runId: string | null, enabled: boolean) {
  return useQuery({
    queryKey: ["events", runId],
    queryFn: () => api<EventPage>(`/api/runs/${runId}/events?limit=1000`),
    enabled: Boolean(runId) && enabled,
  });
}
