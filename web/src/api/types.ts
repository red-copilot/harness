export interface RunSummary {
  run_id: string;
  phase: string;
  outcome?: string;
  task_id?: string;
  target_id?: string;
  preset_id?: string;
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
  revision?: number;
  head_seq?: number;
  artifacts?: number;
  findings?: number;
  duration_ms?: number;
  live?: boolean;
}

export interface RunStateView {
  run_id: string;
  phase: string;
  outcome?: string;
  head_seq: number;
  head_hash?: string;
  board_revision: number;
  goal_candidate?: boolean;
  non_growth_rounds?: number;
  reason_failures?: number;
  stagnated?: boolean;
  started_at?: string;
  finished_at?: string;
  error?: string;
}

export type NodeKind = "goal" | "intent" | "fact" | "finding" | "hint" | string;
export type EdgeRel = "spawns" | "derived_from" | "yields" | "proves" | string;

export interface GraphNode {
  id: string;
  run_id: string;
  kind: NodeKind;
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
  rel: EdgeRel;
  to: string;
  created_at: string;
}

export interface RunGraph {
  run_id: string;
  revision: number;
  nodes: GraphNode[];
  edges: GraphEdge[];
  goals_met: boolean;
  goals_total?: number;
  truncated?: boolean;
}

export interface Claim {
  id: string;
  run_id: string;
  task_id: string;
  kind: string;
  description: string;
  source_intent_id?: string;
  observation_ids?: string[];
  artifact_ids?: string[];
  created_at: string;
}

export interface Intent {
  id: string;
  run_id: string;
  from_claim_ids?: string[];
  description: string;
  state: string;
  executor_id?: string;
  attempt_ids?: string[];
  result_claim_id?: string;
  created_at: string;
  claimed_at?: string;
  concluded_at?: string;
  error?: string;
}

export interface IntentAttempt {
  id: string;
  run_id: string;
  intent_id: string;
  session_id: string;
  phase: string;
  conclusion?: string;
  started_at: string;
  finished_at?: string;
  error?: string;
}

export interface Observation {
  id: string;
  run_id: string;
  intent_id: string;
  attempt_id: string;
  kind: string;
  summary: string;
  target?: string;
  evidence?: Artifact[];
  created_at: string;
}

export interface Artifact {
  id: string;
  run_id: string;
  attempt_id: string;
  session_id: string;
  name: string;
  media_type: string;
  size: number;
  sha256: string;
  redacted?: boolean;
  created_at: string;
}

export interface Board {
  run_id: string;
  revision: number;
  claims?: Claim[];
  intents?: Intent[];
  attempts?: IntentAttempt[];
  observations?: Observation[];
  artifacts?: Artifact[];
  nodes?: GraphNode[];
  edges?: GraphEdge[];
}

export interface RunEvent {
  seq: number;
  schema_version: number;
  run_id: string;
  session_id?: string;
  source: string;
  type: string;
  time: string;
  data?: unknown;
  raw?: unknown;
}

export interface LogRecord {
  seq: number;
  run_id: string;
  session_id?: string;
  stream: string;
  time: string;
  text: string;
}

export interface VerdictRecord {
  run_id: string;
  authority: string;
  success: boolean;
  score?: number;
  message?: string;
  evidence?: unknown;
  created_at: string;
}

export interface ChainStatus {
  ok: boolean;
  head_seq: number;
  head_hash?: string;
  records: number;
  error?: string;
}

export interface Session {
  actor: string;
  role: "viewer" | "operator" | "admin";
  scopes: string[];
  csrf_token?: string;
  expires_at?: string;
}

export interface Health {
  status: string;
  version: string;
  mode: "readonly" | "control";
  schema: number;
  db: string;
  lease: { held: boolean; pid?: number; host?: string; started?: string };
  time: string;
}

export interface Target {
  id: string;
  name: string;
  addresses: string[];
  notes?: string;
  etag?: string;
}

export interface Preset {
  id: string;
  name: string;
  description?: string;
  secret_names: string[];
  policy: Record<string, unknown>;
  workspace_root?: string;
}

export interface AuditEntry {
  seq: number;
  prev_hash: string;
  hash: string;
  actor: string;
  role: string;
  action: string;
  target: string;
  request_id: string;
  remote_addr: string;
  at: string;
  outcome: string;
  detail?: string;
}

export interface StartRunRequest {
  preset_id: string;
  target_id: string;
  task: { id?: string; objective: string };
  policy?: {
    max_total_intents?: number;
    max_attempts_per_intent?: number;
    max_concurrent_attempts?: number;
    max_wall_time_per_attempt?: string;
    budget?: { wall_time?: string };
  };
  idempotency_key?: string;
}

export interface StartRunResult {
  run_id: string;
  phase: string;
  stream_url: string;
  reused?: boolean;
}
