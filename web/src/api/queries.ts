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
