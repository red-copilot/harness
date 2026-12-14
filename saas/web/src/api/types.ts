export interface Health {
  status: string;
  version: string;
  core_version?: string;
  mode: "local" | "control" | "readonly" | string;
  schema: number;
  db: string;
  lease: { held: boolean };
  time: string;
  write_auth: boolean;
}

export interface SessionInfo {
  actor: string;
  role: string;
  scopes: string[];
  write_auth: boolean;
  local_mode: boolean;
}

export interface RunSummary {
  run_id: string;
  phase: string;
  outcome?: string;
  status?: string;
  task_id?: string;
  target_id?: string;
  target_name?: string;
  preset_id?: string;
  actor?: string;
  objective?: string;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  board_revision?: number;
  live?: boolean;
  claims?: number;
  intents?: number;
  attempts?: number;
  observations?: number;
  artifacts?: number;
  nodes?: number;
  edges?: number;
  findings?: number;
  goals_total?: number;
  goals_met?: number;
  duration_ms?: number;
  created?: boolean;
}

export interface RunStateView {
  run_id: string;
  phase: string;
  outcome: string;
  head_seq: number;
  head_hash: string;
  board_revision: number;
  goal_candidate: boolean;
  non_growth_rounds: number;
  reason_failures: number;
  stagnated: boolean;
  started_at: string;
  finished_at: string;
  error: string;
  usage: {
    input_tokens: number;
    output_tokens: number;
    total_tokens: number;
    model_calls: number;
    tool_calls: number;
    cost_usd: number;
  };
}

export interface VerdictView {
  authority: string;
  success: boolean;
  level: number;
  score: number;
  complete?: boolean;
  progress?: string;
  message?: string;
  claims?: { claim_id: string; level: number; note?: string }[];
  evidence?: unknown;
}

export interface RunDetail extends RunSummary {
  created: boolean;
  objective?: string;
  head_seq?: number;
  head_hash?: string;
  revision?: number;
  events?: number;
  state?: RunStateView;
  manifest?: Record<string, unknown>;
  verdict?: VerdictView | null;
  chain_ok?: boolean;
  chain_error?: string;
}

export interface GraphNode {
  id: string;
  run_id: string;
  kind: string;
  state: string;
  priority?: number;
  payload?: unknown;
  created_at: string;
  updated_at?: string;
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
  nodes: GraphNode[];
  edges: GraphEdge[];
  goals_met: boolean;
  goals_total: number;
  goals_proven: number;
  truncated: boolean;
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
  created_at?: string;
}

export interface Intent {
  id: string;
  run_id: string;
  from_claim_ids?: string[];
  description: string;
  state: string;
  class?: string;
  target?: string;
  executor_id?: string;
  attempt_ids?: string[];
  result_claim_id?: string;
  created_at?: string;
  error?: string;
}

export interface IntentAttempt {
  id: string;
  run_id: string;
  intent_id: string;
  session_id: string;
  phase: string;
  conclusion?: string;
  started_at?: string;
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
  facts?: { kind: string; subject: string; predicate: string; value: string }[];
  created_at?: string;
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
  created_at?: string;
}

export interface Board {
  run_id: string;
  revision: number;
  claims: Claim[];
  intents: Intent[];
  attempts: IntentAttempt[];
  observations: Observation[];
  artifacts: Artifact[];
  nodes: GraphNode[];
  edges: GraphEdge[];
}

export interface RunEvent {
  seq: number;
  schema_version: number;
  run_id: string;
  type: string;
  at: string;
  payload?: Record<string, unknown>;
  prev_hash?: string;
  hash?: string;
}

export interface LogRecord {
  seq: number;
  run_id: string;
  session_id?: string;
  stream: string;
  time: string;
  text: string;
}

export interface ChainStatus {
  run_id: string;
  ok: boolean;
  head_seq: number;
  head_hash: string;
  manifest_digest: string;
  records: number;
  verified_at: string;
  error: string;
}

export interface PathNode {
  id: string;
  kind: string;
  state: string;
  label?: string;
  reason?: string;
  rel?: string;
  children?: PathNode[];
}

export interface PathView {
  run_id: string;
  solved: boolean;
  outcome?: string;
  goals: PathNode[];
  side_branches?: PathNode[];
  verdict?: VerdictView;
}

export interface Provenance {
  run_id: string;
  outcome: string;
  authority: string;
  verdict: VerdictView | null;
  goals: { id: string; state: string; reason: string }[];
  proofs: { goal_id: string; evidence_id: string; claim_id: string; artifact_ids: string[] }[];
  chain: ChainStatus;
}

export interface Target {
  id: string;
  name: string;
  addresses: string[];
  notes?: string;
  etag?: string;
  created_at?: string;
  updated_at?: string;
}

export interface Preset {
  id: string;
  name: string;
  description: string;
  kind: string;
  secret_names: string[];
  policy: Record<string, unknown>;
  overrides: string[];
}

export interface AuditEntry {
  seq: number;
  actor: string;
  action: string;
  target: string;
  outcome: string;
  detail: string;
  remote_addr: string;
  at: string;
  hash: string;
}

export interface Capacity {
  max_sessions: number;
  max_runs: number;
  max_queued: number;
  active: number;
  queued: number;
}

export interface SummaryStats {
  runs: number;
  active: number;
  terminal: number;
  succeeded: number;
  success_rate: number;
  by_phase: Record<string, number>;
  by_outcome: Record<string, number>;
  artifacts: number;
  goals_met: number;
}

export interface CreateRunRequest {
  preset_id: string;
  target_id: string;
  task: { id?: string; objective: string; accept_pattern?: string };
  policy?: Record<string, number | undefined>;
  idempotency_key?: string;
}

export interface CreateRunResult {
  run_id: string;
  phase: string;
  stream_url: string;
  reused: boolean;
}
