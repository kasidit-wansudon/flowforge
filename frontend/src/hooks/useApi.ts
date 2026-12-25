import { useCallback, useEffect, useRef, useState } from 'react';
import { errorText } from '../api/client';

interface Result<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
  refetch: () => void;
}

/**
 * Loads data and, with an interval, keeps loading it. key names what is loaded: when
 * it changes, the old data is dropped and late answers for it are ignored.
 */
export function useApi<T>(key: string, load: () => Promise<T>, interval?: (data: T | null) => number): Result<T> {
  const [state, setState] = useState<{ key: string; data: T | null; error: string | null }>({ key: '', data: null, error: null });
  const [round, setRound] = useState(0);
  const latest = useRef({ load, interval });
  latest.current = { load, interval };

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let data: T | null = null;

    const tick = async () => {
      try {
        data = await latest.current.load();
        if (stopped) return;
        setState({ key, data, error: null });
      } catch (e) {
        if (stopped) return;
        setState((old) => ({ key, data: old.key === key ? old.data : null, error: errorText(e) }));
      }
      const wait = latest.current.interval?.(data) ?? 0;
      if (wait > 0) timer = setTimeout(tick, wait);
    };
    void tick();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [key, round]);

  const refetch = useCallback(() => setRound((n) => n + 1), []);
  const current = state.key === key;
  return { data: current ? state.data : null, error: current ? state.error : null, loading: !current, refetch };
}
