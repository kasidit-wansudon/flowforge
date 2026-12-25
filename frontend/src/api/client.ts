import type { LogEntry, Page, Run, Stats, Workflow, WorkflowDefinition, WorkflowStatus } from '../types';

const TOKEN_KEY = 'flowforge_token';

export const getToken = () => localStorage.getItem(TOKEN_KEY) ?? '';
export const setToken = (token: string) =>
  token ? localStorage.setItem(TOKEN_KEY, token) : localStorage.removeItem(TOKEN_KEY);

/** Fired on window when the server refuses the token. */
export const TOKEN_NEEDED = 'flowforge:token-needed';

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export const errorText = (e: unknown) => (e instanceof Error ? e.message : 'Something went wrong');

async function request<T>(
  method: string,
  path: string,
  body?: { type: string; text: string },
  headers: Record<string, string> = {},
): Promise<T> {
  if (body) headers['Content-Type'] = body.type;
  if (getToken()) headers.Authorization = `Bearer ${getToken()}`;

  let response: Response;
  try {
    response = await fetch(`/api/v1${path}`, { method, headers, body: body?.text });
  } catch {
    throw new ApiError(0, 'The server cannot be reached');
  }
  if (response.status === 401) window.dispatchEvent(new Event(TOKEN_NEEDED));
  if (!response.ok) {
    const answer = (await response.json().catch(() => ({}))) as { error?: string };
    throw new ApiError(response.status, answer.error ?? `The server answered ${response.status}`);
  }
  return (response.status === 204 ? undefined : await response.json()) as T;
}

const json = (value: unknown) => ({ type: 'application/json', text: JSON.stringify(value) });

/** A definition as an object, or the YAML text that somebody has written. */
const definition = (def: WorkflowDefinition | string) => (typeof def === 'string' ? { type: 'application/yaml', text: def } : json(def));

function query(params: Record<string, string | number | undefined>): string {
  const q = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') q.set(key, String(value));
  }
  return q.size ? `?${q}` : '';
}

const id = encodeURIComponent;

export const api = {
  workflow: {
    list: (p: { page?: number; pageSize?: number; search?: string; status?: string }) =>
      request<Page<Workflow>>('GET', `/workflows${query({ page: p.page, page_size: p.pageSize, search: p.search, status: p.status })}`),
    get: (workflow: string) => request<Workflow>('GET', `/workflows/${id(workflow)}`),
    /** The server checks the definition. */
    create: (def: WorkflowDefinition | string) => request<Workflow>('POST', '/workflows', definition(def)),
    /** Fails with status 412 if version is not the current one any more. */
    update: (workflow: string, def: WorkflowDefinition | string, version: number) =>
      request<Workflow>('PUT', `/workflows/${id(workflow)}`, definition(def), { 'If-Match': String(version) }),
    setStatus: (workflow: string, status: WorkflowStatus) =>
      request<Workflow>('PUT', `/workflows/${id(workflow)}/status`, json({ status })),
    delete: (workflow: string) => request<void>('DELETE', `/workflows/${id(workflow)}`),
    /** Takes the parameters as JSON text: reading it here would round long numbers. */
    trigger: (workflow: string, params: string) =>
      request<{ run_id: string }>('POST', `/workflows/${id(workflow)}/trigger`, { type: 'application/json', text: `{"params":${params}}` }),
  },
  run: {
    list: (p: { page?: number; pageSize?: number; workflowId?: string; status?: string }) =>
      request<Page<Run>>('GET', `/runs${query({ page: p.page, page_size: p.pageSize, workflow_id: p.workflowId, status: p.status })}`),
    get: (run: string) => request<Run>('GET', `/runs/${id(run)}`),
    cancel: (run: string) => request<void>('POST', `/runs/${id(run)}/cancel`),
    retry: (run: string) => request<{ run_id: string }>('POST', `/runs/${id(run)}/retry`),
    logs: (run: string, after: number) => request<LogEntry[]>('GET', `/runs/${id(run)}/logs${query({ after })}`),
  },
  stats: () => request<Stats>('GET', '/stats'),
};

export default api;
