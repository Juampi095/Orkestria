import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client';
import { ApiError } from '../../api/errors';
import type { components } from '../../api/schema.gen';
import { workspaceHeader } from '../workflows/queries';

type Webhook = components['schemas']['Webhook'];

const webhookKey = (workspaceId: string, workflowId: string) => [
  'workspaces',
  workspaceId,
  'webhooks',
  workflowId,
];

/** The workflow's webhook, or null if it was never created. */
export function useWebhook(workspaceId: string, workflowId: string) {
  return useQuery({
    queryKey: webhookKey(workspaceId, workflowId),
    queryFn: async ({ signal }): Promise<Webhook | null> => {
      try {
        return await unwrap(
          api.GET('/api/v1/workflows/{workflowId}/webhook', {
            params: { header: workspaceHeader(workspaceId), path: { workflowId } },
            signal,
          }),
        );
      } catch (error) {
        if (error instanceof ApiError && error.code === 'webhook_not_found') return null;
        throw error;
      }
    },
  });
}

/** Creates the webhook, or replaces its secret. The result has the only copy of the secret. */
export function useRotateWebhook(workspaceId: string, workflowId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      unwrap(
        api.POST('/api/v1/workflows/{workflowId}/webhook', {
          params: { header: workspaceHeader(workspaceId), path: { workflowId } },
        }),
      ),
    // El secreto no se guarda en la caché: al cerrar el diálogo no queda copia.
    gcTime: 0,
    // Sin esperarla: el secreto tiene que verse apenas llega.
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: webhookKey(workspaceId, workflowId) });
    },
  });
}
