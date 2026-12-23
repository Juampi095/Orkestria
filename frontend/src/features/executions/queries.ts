import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { api, unwrap, unwrapExact } from '../../api/client';
import type { components } from '../../api/schema.gen';
import { workflowsKey, workspaceHeader } from '../workflows/queries';

type Schemas = components['schemas'];
export type Execution = Schemas['Execution'];
export type ExecutionSummary = Schemas['ExecutionSummary'];
export type ExecutionStatus = Schemas['ExecutionStatus'];
export type NodeExecution = Schemas['NodeExecution'];
export type ExecutionEvent = Schemas['ExecutionEvent'];

const POLL_INTERVAL_MS = 2000;

const executionsKey = (workspaceId: string) => ['workspaces', workspaceId, 'executions'];

function isFinished(status: ExecutionStatus): boolean {
  return status === 'SUCCEEDED' || status === 'FAILED' || status === 'CANCELLED';
}

/** A workflow's executions, newest first. Polls while a loaded one is unfinished. */
export function useExecutions(
  workspaceId: string,
  workflowId: string,
  status: ExecutionStatus | undefined,
) {
  return useInfiniteQuery({
    queryKey: [...executionsKey(workspaceId), 'list', workflowId, status],
    queryFn: ({ pageParam, signal }) =>
      unwrap(
        api.GET('/api/v1/executions', {
          params: {
            header: workspaceHeader(workspaceId),
            query: { workflow_id: workflowId, status, cursor: pageParam },
          },
          signal,
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor,
    // Al cambiar el filtro, la lista anterior queda hasta que llega la nueva.
    placeholderData: keepPreviousData,
    refetchInterval: ({ state }) =>
      state.data?.pages.some((page) => page.items.some((item) => !isFinished(item.status)))
        ? POLL_INTERVAL_MS
        : false,
  });
}

/** An execution with its nodes and events. Polls until it finishes. */
export function useExecution(workspaceId: string, executionId: string) {
  const params = { header: workspaceHeader(workspaceId), path: { executionId } };
  return useQuery({
    queryKey: [...executionsKey(workspaceId), 'detail', executionId],
    // Igual que en useWorkflow: combinar respuestas rompe los números grandes.
    structuralSharing: false,
    queryFn: async ({ signal }) => {
      const options = { parseAs: 'text', params, signal } as const;
      // La ejecución va primero y sola: si ya terminó, lo que se lee después es definitivo.
      // En paralelo, el último polling podría traer el final sin los últimos nodos.
      const execution = await unwrapExact<Execution>(
        api.GET('/api/v1/executions/{executionId}', options),
      );
      const [nodes, events] = await Promise.all([
        unwrapExact<{ items: NodeExecution[] }>(
          api.GET('/api/v1/executions/{executionId}/nodes', options),
        ),
        unwrapExact<{ items: ExecutionEvent[] }>(
          api.GET('/api/v1/executions/{executionId}/events', options),
        ),
      ]);
      return { execution, nodes: nodes.items, events: events.items };
    },
    refetchInterval: ({ state }) =>
      state.data && !isFinished(state.data.execution.status) ? POLL_INTERVAL_MS : false,
  });
}

export function useStartExecution(workspaceId: string, workflowId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (payload: unknown) =>
      unwrap(
        api.POST('/api/v1/workflows/{workflowId}/executions', {
          params: { header: workspaceHeader(workspaceId), path: { workflowId } },
          body: { payload },
        }),
      ),
    onSettled: (_data, error) => {
      void queryClient.invalidateQueries({ queryKey: executionsKey(workspaceId) });
      // Un rechazo puede ser porque el workflow cambió (se pausó, tiene otro trigger).
      if (error) void queryClient.invalidateQueries({ queryKey: workflowsKey(workspaceId) });
    },
  });
}

export function useCancelExecution(workspaceId: string, executionId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      unwrap(
        api.POST('/api/v1/executions/{executionId}/cancel', {
          params: { header: workspaceHeader(workspaceId), path: { executionId } },
        }),
      ),
    // También si falla: un 409 significa que terminó antes.
    onSettled: () => queryClient.invalidateQueries({ queryKey: executionsKey(workspaceId) }),
  });
}
