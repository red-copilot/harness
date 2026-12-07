export type ProjectStatus = "active" | "stopped" | "completed";
export type ProjectTab =
  | "overview"
  | "facts"
  | "intents"
  | "graph"
  | "events"
  | "verify-export";

export interface V6PackRef {
  id: string;
  version: string;
  digest: string;
}

export interface V6PackAction {
  name: string;
  required_capabilities: string[];
}

export interface V6Pack {
  id: string;
  version: string;
  actions: V6PackAction[];
}

export interface V6PackList {
  packs: V6Pack[];
}

export interface V6Target {
  id: string;
  description: string;
  metadata?: unknown;
}

export interface V6Project {
  id: string;
  origin_fact_id: string;
  goal_fact_id: string;
  pack: V6PackRef;
  target: V6Target;
  status: ProjectStatus;
  completion_intent_id?: string;
  revision: number;
  reopen_count: number;
  created_at: string;
  updated_at: string;
}

export interface V6ProjectList {
  projects: V6Project[];
}

export interface V6Fact {
  id: string;
  project_id: string;
  kind: string;
  description: string;
  payload?: unknown;
  evidence_refs?: string[];
  asserted_by: string;
  created_at: string;
}

export interface V6Reference {
  kind: "fact" | "intent";
  id: string;
}

export interface V6Intent {
  id: string;
  project_id: string;
  from: V6Reference[];
  to?: V6Reference;
  kind: string;
  action: string;
  priority: number;
  payload?: unknown;
  state: string;
  creator: string;
  claimed_by?: string;
  lease_token?: string;
  fence: number;
  heartbeat_at?: string;
  expires_at?: string;
  concluded_at?: string;
  conclusion_fact_ids?: string[];
  reason?: string;
}

export interface V6Hint {
  id: string;
  project_id: string;
  author: string;
  body: string;
  state: string;
  created_at: string;
  withdrawn_at?: string;
  reason?: string;
}

export interface V6GraphNode {
  id: string;
  kind: string;
  state?: string;
  fact_kind?: string;
  intent_kind?: string;
}

export interface V6GraphEdge {
  from: string;
  to: string;
  kind: string;
}

export interface V6ProjectGraph {
  project_id: string;
  revision: number;
  head_seq: number;
  head_hash: string;
  nodes: V6GraphNode[];
  edges: V6GraphEdge[];
}

export interface V6Event {
  project_id: string;
  seq: number;
  type: string;
  schema_version: number;
  at: string;
  command_id: string;
  actor: string;
  payload: unknown;
  prev_hash: string;
  hash: string;
}

export interface V6EventPage {
  events: V6Event[];
  next_after?: number;
}

export interface V6VerifyResult {
  project_id: string;
  valid: boolean;
  revision: number;
  head_seq: number;
  head_hash: string;
}

export interface V6WriteResult {
  project_id: string;
  event_seq: number;
  revision: number;
  replayed: boolean;
}

export interface CreateProjectInput {
  origin: string;
  goal: string;
  target: {
    id: string;
    description: string;
    metadata?: unknown;
  };
  pack: {
    id: string;
    version: string;
  };
}

export interface ReopenFeedback {
  description: string;
  evidence_refs?: string[];
}
