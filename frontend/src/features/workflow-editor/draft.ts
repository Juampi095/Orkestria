import { useEffect } from 'react';
import { parseJson } from '../../lib/json';
import type { Definition } from './graph';
import type { Version } from '../workflows/queries';

/** Unsaved changes of a workflow, kept in the tab in case the session ends or the page reloads. */
export interface Draft {
  /** Another person may sign in on the same tab. */
  userId: string;
  /** The version the changes were made on. */
  base: Version;
  definition: Definition;
}

const storageKey = (workflowId: string) => `orkestria.draft.${workflowId}`;

export function readDraft(workflowId: string, userId: string): Draft | null {
  const raw = sessionStorage.getItem(storageKey(workflowId));
  if (!raw) return null;
  try {
    const draft = parseJson(raw) as Draft;
    return draft.userId === userId ? draft : null;
  } catch {
    return null;
  }
}

export function removeDraft(workflowId: string) {
  sessionStorage.removeItem(storageKey(workflowId));
}

/**
 * Keeps the stored draft in step with the editor; null when there is nothing unsaved.
 * In read-only mode it is left as it was: the user may be able to edit again later.
 */
export function useStoredDraft(workflowId: string, draft: Draft | null, readOnly: boolean) {
  const serialized = draft && JSON.stringify(draft);
  useEffect(() => {
    if (readOnly) return;
    if (serialized === null) {
      removeDraft(workflowId);
      return;
    }
    try {
      sessionStorage.setItem(storageKey(workflowId), serialized);
    } catch {
      // Sin espacio en el almacenamiento, se sigue editando sin copia.
    }
  }, [workflowId, serialized, readOnly]);
}
