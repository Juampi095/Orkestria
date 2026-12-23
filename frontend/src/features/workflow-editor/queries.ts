import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, unwrap, unwrapExact } from '../../api/client';
import {
  workflowKey,
  workflowsKey,
  workspaceHeader,
  type Version,
  type WorkflowDetail,
} from '../workflows/queries';
import type { Definition } from './graph';

interface Submission {
  definition: Definition;
  /** The version that already holds this definition, or null if it has to be saved. */
  savedVersionId: string | null;
  /** Number of the latest version the user knows about. */
  latestKnown: number;
  publish: boolean;
}

/**
 * Saves the definition as a new version if it changed and, if asked, publishes it.
 * If someone else saved in between, it stops before publishing: `unseenVersion` is
 * the version whose changes the user has not seen. The API does not detect it.
 */
export function useSubmitDefinition(
  workspaceId: string,
  workflowId: string,
  onSaved: (version: Version) => void,
) {
  const queryClient = useQueryClient();
  const params = { header: workspaceHeader(workspaceId), path: { workflowId } };
  return useMutation({
    mutationFn: async ({ definition, savedVersionId, latestKnown, publish }: Submission) => {
      let versionId = savedVersionId;
      if (versionId === null) {
        const version = await unwrapExact<Version>(
          api.POST('/api/v1/workflows/{workflowId}/versions', {
            params,
            body: { definition },
            parseAs: 'text',
          }),
        );
        // Antes de publicar: si eso falla, la versión igual quedó guardada.
        onSaved(version);
        // Si se sale antes de que termine el refresco, al volver tiene que estar esta versión.
        queryClient.setQueryData<WorkflowDetail>(
          workflowKey(workspaceId, workflowId),
          (detail) => detail && { ...detail, latest_version: version },
        );
        versionId = version.id;
        if (version.version_number > latestKnown + 1) {
          return { unseenVersion: version.version_number - 1 };
        }
      }
      if (publish) {
        await unwrap(
          api.POST('/api/v1/workflows/{workflowId}/publish', {
            params,
            body: { version_id: versionId },
          }),
        );
      }
      return { unseenVersion: null };
    },
    // La clave de la lista es prefijo de la del workflow: se refrescan las dos.
    onSettled: () => queryClient.invalidateQueries({ queryKey: workflowsKey(workspaceId) }),
  });
}
