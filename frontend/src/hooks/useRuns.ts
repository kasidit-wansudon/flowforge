import { useEffect, useState } from 'react';
import { api, errorText } from '../api/client';
import type { LogEntry } from '../types';
import { useApi } from './useApi';

export function useRuns(options: { page?: number; pageSize?: number; workflowId?: string; status?: string }) {
  const { data, ...rest } = useApi(`runs ${JSON.stringify(options)}`, () => api.run.list(options), () => 5000);
  return { runs: data?.data ?? [], total: data?.total ?? 0, ...rest };
}

/** Loads a run every second until it has ended. */
export function useRun(id: string) {
  const { data, ...rest } = useApi(`run ${id}`, () => api.run.get(id), (run) => (run && run.status !== 'running' ? 0 : 1000));
  return { run: data, ...rest };
}

/**
 * Reads a log to its end, which can take several requests, and while the run is active
 * also what is added to it. Returns a function that stops this.
 */
export function followLog(
  load: (after: number) => Promise<LogEntry[]>,
  active: boolean,
  onChange: (logs: LogEntry[], error: string | null) => void,
): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let logs: LogEntry[] = [];
  const tick = async () => {
    let error: string | null = null;
    let ended = false;
    try {
      const more = await load(logs.at(-1)?.seq ?? 0);
      ended = more.length === 0;
      logs = [...logs, ...more];
    } catch (e) {
      error = errorText(e);
    }
    if (stopped) return;
    onChange(logs, error);
    if (active || error) timer = setTimeout(tick, 1000);
    else if (!ended) void tick();
  };
  void tick();
  return () => {
    stopped = true;
    clearTimeout(timer);
  };
}

/** Collects the log of a run; active says whether more lines can come. */
export function useRunLogs(id: string, active: boolean) {
  const [state, setState] = useState<{ id: string; logs: LogEntry[] | null; error: string | null }>({ id, logs: null, error: null });

  // When the run ends the log is loaded once more, from the start.
  useEffect(() => followLog((after) => api.run.logs(id, after), active, (logs, error) => setState({ id, logs, error })), [id, active]);

  const current = state.id === id;
  return { logs: (current && state.logs) || [], loading: !current || state.logs === null, error: current ? state.error : null };
}
