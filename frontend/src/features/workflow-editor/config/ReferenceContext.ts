import { createContext, useContext } from 'react';
import type { NodeType } from '../nodeCatalog';

export interface ReferenceSource {
  nodeId: string;
  nodeType: NodeType;
  /** JSON Pointers worth suggesting for its output. */
  paths: string[];
}

/** Nodes whose output the selected one can use: the ones that run before it, nearest first. */
export const ReferenceContext = createContext<ReferenceSource[]>([]);

export function useReferenceSources(): ReferenceSource[] {
  return useContext(ReferenceContext);
}
