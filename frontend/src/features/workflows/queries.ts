import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client';
import type { components } from '../../api/schema.gen';

export type Workflow = components['schemas']['Workflow'];
export type LifecycleAction = 'pause' | 'resume' | 'archive';

// El workspace va en la clave: cada uno tiene su propia caché.
export const workflowsKey = (workspaceId: string) => ['workspaces', workspaceId, 'workflows'];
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
