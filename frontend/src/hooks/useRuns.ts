import { useCallback, useEffect, useState } from 'react';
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

/** Collects the log of a run; active says whether more lines can come. */
export function useRunLogs(id: string, active: boolean) {
  const [state, setState] = useState<{ id: string; logs: LogEntry[] | null; error: string | null }>({ id, logs: null, error: null });

  const fetchNew = useCallback(async (known: LogEntry[]) => {
    const more = await api.run.logs(id, known.at(-1)?.seq ?? 0);
    return more.length ? [...known, ...more] : known;
  }, [id]);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let logs: LogEntry[] = [];
    const tick = async () => {
      let error: string | null = null;
      try {
        logs = await fetchNew(logs);
      } catch (e) {
        error = errorText(e);
      }
      if (stopped) return;
      setState({ id, logs, error });
      if (active || error) timer = setTimeout(tick, 1000);
    };
    void tick();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
    // When the run ends the log is loaded once more, from the start.
  }, [id, active, fetchNew]);

  const current = state.id === id;
  return { logs: (current && state.logs) || [], loading: !current || state.logs === null, error: current ? state.error : null };
}
