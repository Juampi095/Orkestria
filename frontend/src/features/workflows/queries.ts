import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap, unwrapExact } from '../../api/client';
import type { components, operations } from '../../api/schema.gen';

export type Workflow = components['schemas']['Workflow'];
export type Version = components['schemas']['Version'];
export type WorkflowDetail =
  operations['getWorkflow']['responses'][200]['content']['application/json'];
export type LifecycleAction = 'pause' | 'resume' | 'archive';

// El workspace va en la clave: cada uno tiene su propia caché.
export const workflowsKey = (workspaceId: string) => ['workspaces', workspaceId, 'workflows'];
export const workflowKey = (workspaceId: string, workflowId: string) => [
  ...workflowsKey(workspaceId),
  workflowId,
];
export const workspaceHeader = (workspaceId: string) => ({ 'X-Workspace-ID': workspaceId });

export function useWorkflows(workspaceId: string) {
  return useInfiniteQuery({
    queryKey: workflowsKey(workspaceId),
    queryFn: ({ pageParam, signal }) =>
      unwrap(
        api.GET('/api/v1/workflows', {
          params: { header: workspaceHeader(workspaceId), query: { cursor: pageParam } },
          signal,
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor,
  });
}

export function useWorkflow(workspaceId: string, workflowId: string) {
  return useQuery({
    queryKey: workflowKey(workspaceId, workflowId),
    // Al combinar respuestas, TanStack Query copia los objetos, y un JSON.rawJSON
    // (número grande) copiado deja de serializarse como número.
    structuralSharing: false,
    queryFn: ({ signal }) =>
      unwrapExact<WorkflowDetail>(
        api.GET('/api/v1/workflows/{workflowId}', {
          parseAs: 'text',
          params: { header: workspaceHeader(workspaceId), path: { workflowId } },
          signal,
        }),
      ),
  });
}

export function useCreateWorkflow(workspaceId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { name: string; description: string }) =>
      unwrap(
        api.POST('/api/v1/workflows', {
          params: { header: workspaceHeader(workspaceId) },
          // Un borrador puede guardarse sin nodos: se validan al publicar (ADR-012).
          body: { ...input, definition: { schema_version: '1.0', nodes: [], edges: [] } },
        }),
      ),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: workflowsKey(workspaceId) }),
  });
}

export function useWorkflowLifecycle(workspaceId: string, workflowId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (action: LifecycleAction) =>
      unwrap(
        api.POST(`/api/v1/workflows/{workflowId}/${action}`, {
          params: { header: workspaceHeader(workspaceId), path: { workflowId } },
        }),
      ),
    // También si falla: un 409 significa que la lista mostraba un estado viejo.
    onSettled: () => queryClient.invalidateQueries({ queryKey: workflowsKey(workspaceId) }),
  });
}
