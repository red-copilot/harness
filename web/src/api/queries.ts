import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { api, type RunFilters } from "./client";

const isLive = (phase?: string) => Boolean(phase) && phase !== "terminal";

export function useRuns(filters: RunFilters) {
  return useInfiniteQuery({
    queryKey: ["runs", filters],
    initialPageParam: null as string | null,
    queryFn: ({ pageParam, signal }) =>
      api.listRuns({ ...filters, cursor: pageParam ?? null }, signal),
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    refetchInterval: 5000,
  });
}

export function useRun(runId: string | null) {
  return useQuery({
    queryKey: ["run", runId],
    queryFn: ({ signal }) => api.getRun(runId as string, signal),
    enabled: Boolean(runId),
    refetchInterval: (query) => (isLive(query.state.data?.phase) ? 2000 : false),
  });
}

export function useRunState(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["state", runId],
    queryFn: ({ signal }) => api.getState(runId as string, signal),
    enabled: Boolean(runId),
    refetchInterval: live ? 2000 : false,
  });
}

export function useGraph(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["graph", runId],
    queryFn: ({ signal }) => api.getGraph(runId as string, signal),
    enabled: Boolean(runId),
    refetchInterval: live ? 3000 : false,
  });
}

export function useBoard(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["board", runId],
    queryFn: ({ signal }) => api.getBoard(runId as string, signal),
    enabled: Boolean(runId),
    refetchInterval: live ? 3000 : false,
  });
}

export function useVerdict(runId: string | null) {
  return useQuery({
    queryKey: ["verdict", runId],
    queryFn: ({ signal }) => api.getVerdict(runId as string, signal),
    enabled: Boolean(runId),
  });
}

export function useChain(runId: string | null) {
  return useQuery({
    queryKey: ["chain", runId],
    queryFn: ({ signal }) => api.getChain(runId as string, signal),
    enabled: Boolean(runId),
  });
}

export function useArtifacts(runId: string | null, live: boolean) {
  return useQuery({
    queryKey: ["artifacts", runId],
    queryFn: ({ signal }) => api.listArtifacts(runId as string, signal),
    enabled: Boolean(runId),
    refetchInterval: live ? 5000 : false,
  });
}

export function useReport(runId: string | null, format: "md" | "json") {
  return useQuery({
    queryKey: ["report", runId, format],
    queryFn: ({ signal }) => api.getReport(runId as string, format, signal),
    enabled: Boolean(runId),
  });
}

export function useSession() {
  return useQuery({
    queryKey: ["session"],
    queryFn: ({ signal }) => api.getSession(signal),
    retry: false,
    staleTime: 30_000,
  });
}

export function useHealth() {
  return useQuery({
    queryKey: ["health"],
    queryFn: ({ signal }) => api.getHealth(signal),
    retry: false,
  });
}

export function useTargets() {
  return useQuery({
    queryKey: ["targets"],
    queryFn: ({ signal }) => api.listTargets(signal),
  });
}

export function usePresets() {
  return useQuery({
    queryKey: ["presets"],
    queryFn: ({ signal }) => api.listPresets(signal),
  });
}

export function useAudit(filters: { actor?: string; action?: string } = {}, enabled = true) {
  return useInfiniteQuery({
    queryKey: ["audit", filters],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => api.listAudit({ ...filters, after: Number(pageParam) || 0 }, signal),
    getNextPageParam: (last, pages) => (last.hasMore ? Number(last.next ?? pages.length * 500) : undefined),
    enabled,
  });
}
