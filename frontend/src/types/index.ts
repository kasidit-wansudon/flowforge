// The types of the REST API, see internal/store and internal/workflow/definition.

export type WorkflowStatus = 'active' | 'inactive';
export type RunStatus = 'running' | 'success' | 'failed' | 'cancelled';
export type TaskStatus = 'pending' | 'running' | 'success' | 'failed' | 'skipped' | 'cancelled';
export type TaskType = 'http' | 'script' | 'condition' | 'delay';
export type LogLevel = 'info' | 'warn' | 'error';

export interface Workflow {
  id: string;
  name: string;
  description: string;
  version: number;
  status: WorkflowStatus;
  task_count: number;
  created_at: string;
  updated_at: string;
  /** Only when a single workflow is requested. */
  definition?: WorkflowDefinition;
}

export interface WorkflowDefinition {
  id?: string;
  name: string;
  description?: string;
  version?: number;
  triggers?: TriggerDefinition[];
  tasks: TaskDefinition[];
  on_failure?: { webhook?: string };
  timeout?: string;
  metadata?: Record<string, string>;
}

export interface TaskDefinition {
  id: string;
  name?: string;
  type: TaskType;
  config?: Record<string, unknown>;
  depends_on?: string[];
  /** Like "30s" or "5m". */
  timeout?: string;
  retry?: RetryConfig;
  condition?: string;
}

export interface RetryConfig {
  max_retries: number;
  initial_delay?: string;
  max_delay?: string;
  multiplier?: number;
  strategy?: 'fixed' | 'linear' | 'exponential';
}

export interface TriggerDefinition {
  type: 'cron' | 'webhook' | 'manual';
  config?: Record<string, unknown>;
}

export interface Run {
  id: string;
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  status: RunStatus;
  trigger: string;
  params: Record<string, unknown>;
  error?: string;
  started_at: string;
  ended_at?: string;
  tasks: TaskState[];
  /** Only when a single run is requested. */
  definition?: WorkflowDefinition;
}

export interface TaskState {
  id: string;
  status: TaskStatus;
  attempt: number;
  output?: Record<string, unknown>;
  error?: string;
  started_at?: string;
  ended_at?: string;
}

export interface LogEntry {
  seq: number;
  timestamp: string;
  level: LogLevel;
  task_id?: string;
  message: string;
}

export interface Stats {
  workflows: number;
  active_runs: number;
  success_rate: number | null;
  avg_duration_ms: number | null;
  by_status: Partial<Record<RunStatus, number>>;
  hours: { time: string; success: number; failed: number; other: number }[];
  recent_runs: Run[];
}

export interface Page<T> {
  data: T[];
  total: number;
  page: number;
  page_size: number;
}
