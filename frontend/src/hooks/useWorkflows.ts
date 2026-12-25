import { api } from '../api/client';
import { useApi } from './useApi';

export function useWorkflows(options: { page: number; pageSize: number; search?: string; status?: string }) {
  const { data, ...rest } = useApi(`workflows ${JSON.stringify(options)}`, () => api.workflow.list(options));
  return { workflows: data?.data ?? [], total: data?.total ?? 0, ...rest };
}

export function useWorkflow(id: string | undefined) {
  const { data, ...rest } = useApi(`workflow ${id}`, () => (id ? api.workflow.get(id) : Promise.resolve(null)));
  return { workflow: data, ...rest };
}
