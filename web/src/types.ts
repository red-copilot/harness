// Types mirroring the read-only HTTP API in internal/api/server.go. They are
// hand-written rather than generated so a wire change is a compile error here.

export interface RunSummary {
  run_id: string;
  phase: string;
  outcome?: string;
  task_id?: string;
  target_id?: string;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  claims: number;
  intents: number;
  attempts: number;
  nodes: number;
  goals_met: number;
  goals_total: number;
}

export interface GraphNode {
  id: string;
  run_id: string;
  kind: string;
  state: string;
  priority?: number;
  payload?: unknown;
  created_at: string;
  updated_at: string;
  source_intent_id?: string;
  reason?: string;
}

export interface GraphEdge {
  run_id: string;
  from: string;
  rel: string;
  to: string;
  created_at: string;
}

export interface RunGraph {
  run_id: string;
  revision: number;
  nodes: GraphNode[] | null;
  edges: GraphEdge[] | null;
  goals_met: boolean;
}

export interface RunEvent {
  seq: number;
  run_id: string;
  type: string;
  source?: string;
  time: string;
  data?: unknown;
  hash?: string;
}

export interface LogRecord {
  seq: number;
  run_id: string;
  session_id: string;
  stream: string;
  text: string;
  time: string;
}

export interface Verdict {
  run_id: string;
  authority: string;
  success: boolean;
  score?: number;
  message?: string;
  created_at: string;
}
