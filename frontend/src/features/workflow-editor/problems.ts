import { ApiError } from '../../api/errors';
import type { Definition } from './graph';

export interface LocatedProblem {
  /** Null when it is about the whole workflow. */
  nodeId: string | null;
  /** Where in the node's configuration, for example `left/node_id`; empty if it is the node itself. */
  field: string;
  message: string;
}

// Al guardar, los paths apuntan al body (/definition/nodes/0); al publicar, a la definición (/nodes/0).
const ELEMENT_PATH = /^(?:\/definition)?\/(nodes|edges)\/(\d+)(?:\/config\/(.+))?/;

/**
 * Validation problems with the node each one belongs to. `definition` has to be
 * the one the API validated: paths use positions, which change when editing.
 */
export function locateProblems(error: Error | null, definition: Definition): LocatedProblem[] {
  if (!(error instanceof ApiError)) return [];
  return error.details.map(({ path = '', message }) => {
    const [, collection, index, field = ''] = ELEMENT_PATH.exec(path) ?? [];
    const nodeId =
      collection === 'edges'
        ? definition.edges?.[Number(index)]?.target_node_id
        : definition.nodes?.[Number(index)]?.id;
    return { nodeId: nodeId ?? null, field, message };
  });
}
