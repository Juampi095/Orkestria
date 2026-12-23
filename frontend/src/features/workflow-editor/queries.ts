import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, unwrap } from '../../api/client';
import type { components } from '../../api/schema.gen';
import { workflowsKey, workspaceHeader } from '../workflows/queries';
import type { Definition } from './graph';

export type Version = components['schemas']['Version'];

const workflowKey = (workspaceId: string, workflowId: string) => [
  ...workflowsKey(workspaceId),
  workflowId,
];

export function useWorkflow(workspaceId: string, workflowId: string) {
  return useQuery({
    queryKey: workflowKey(workspaceId, workflowId),
    queryFn: ({ signal }) =>
      unwrap(
        api.GET('/api/v1/workflows/{workflowId}', {
          params: { header: workspaceHeader(workspaceId), path: { workflowId } },
          signal,
        }),
      ),
  });
}

interface Submission {
  definition: Definition;
  /** The version that already holds this definition, or null if it has to be saved. */
  savedVersionId: string | null;
  publish: boolean;
}

/** Saves the definition as a new version if it changed and, if asked, publishes it. */
export function useSubmitDefinition(
  workspaceId: string,
  workflowId: string,
  onSaved: (version: Version) => void,
) {
  const queryClient = useQueryClient();
  const params = { header: workspaceHeader(workspaceId), path: { workflowId } };
  return useMutation({
    mutationFn: async ({ definition, savedVersionId, publish }: Submission) => {
      let versionId = savedVersionId;
      if (versionId === null) {
        const version = await unwrap(
          api.POST('/api/v1/workflows/{workflowId}/versions', { params, body: { definition } }),
        );
        // Antes de publicar: si eso falla, la versión igual quedó guardada.
        onSaved(version);
        versionId = version.id;
      }
      if (publish) {
        await unwrap(
          api.POST('/api/v1/workflows/{workflowId}/publish', {
            params,
            body: { version_id: versionId },
          }),
        );
      }
    },
    // La clave de la lista es prefijo de la del workflow: se refrescan las dos.
    onSettled: () => queryClient.invalidateQueries({ queryKey: workflowsKey(workspaceId) }),
  });
}
