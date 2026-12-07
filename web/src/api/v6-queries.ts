import { useQuery } from "@tanstack/react-query";
import { useV6Auth } from "../app/v6-auth-context";

export function useV6Projects() {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-projects", configured, credentialVersion],
    queryFn: ({ signal }) => client.listProjects(signal),
    enabled: configured,
    refetchInterval: 5000,
  });
}

export function useV6Packs() {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-packs", configured, credentialVersion],
    queryFn: ({ signal }) => client.listPacks(signal),
    enabled: configured,
  });
}

export function useV6Project(projectId: string | null) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-project", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.getProject(projectId as string, signal),
    enabled: configured && Boolean(projectId),
    refetchInterval: 3000,
  });
}

export function useV6Facts(projectId: string | null, enabled = true) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-facts", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.listFacts(projectId as string, signal),
    enabled: configured && enabled && Boolean(projectId),
    refetchInterval: 3000,
  });
}

export function useV6Intents(projectId: string | null, enabled = true) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-intents", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.listIntents(projectId as string, signal),
    enabled: configured && enabled && Boolean(projectId),
    refetchInterval: 3000,
  });
}

export function useV6Hints(projectId: string | null, enabled = true) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-hints", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.listHints(projectId as string, signal),
    enabled: configured && enabled && Boolean(projectId),
  });
}

export function useV6Graph(projectId: string | null, enabled = true) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-graph", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.getGraph(projectId as string, signal),
    enabled: configured && enabled && Boolean(projectId),
    refetchInterval: 3000,
  });
}

export function useV6Events(projectId: string | null, enabled = true) {
  const { client, configured, credentialVersion } = useV6Auth();
  return useQuery({
    queryKey: ["v6-events", projectId, configured, credentialVersion],
    queryFn: ({ signal }) => client.listEvents(projectId as string, 0, 500, signal),
    enabled: configured && enabled && Boolean(projectId),
    refetchInterval: 5000,
  });
}
