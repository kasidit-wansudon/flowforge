import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { LogEntry } from '../types';
import { followLog } from './useRuns';

const lines = (from: number, to: number): LogEntry[] =>
  Array.from({ length: to - from }, (_, i) => ({ seq: from + i + 1, timestamp: '', level: 'info', message: `line ${from + i + 1}` }));

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

it('loads the log of an ended run to its end, in parts', async () => {
  const load = vi.fn(async (after: number) => lines(after, Math.min(after + 5000, 11002)));
  const onChange = vi.fn();
  followLog(load, false, onChange);
  await vi.advanceTimersByTimeAsync(5000);
  expect(onChange.mock.lastCall![0]).toHaveLength(11002);
  expect(onChange.mock.lastCall![0].at(-1).message).toBe('line 11002');
  expect(load).toHaveBeenCalledTimes(4); // the last answer is empty
});

it('keeps asking while the run is active and after an error, until it is stopped', async () => {
  let known = 2;
  const load = vi.fn(async (after: number) => {
    if (load.mock.calls.length === 2) throw new Error('gone');
    return lines(after, known);
  });
  const onChange = vi.fn();
  const stop = followLog(load, true, onChange);
  await vi.advanceTimersByTimeAsync(0);
  expect(onChange).toHaveBeenLastCalledWith(lines(0, 2), null);
  known = 3;
  await vi.advanceTimersByTimeAsync(1000);
  expect(onChange).toHaveBeenLastCalledWith(lines(0, 2), 'gone');
  await vi.advanceTimersByTimeAsync(1000);
  expect(onChange).toHaveBeenLastCalledWith(lines(0, 3), null);
  stop();
  await vi.advanceTimersByTimeAsync(5000);
  expect(load).toHaveBeenCalledTimes(3);
});
