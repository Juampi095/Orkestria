import { MAX_NODES, type EditorNode } from './graph';
import { NODE_CATALOG, NODE_TYPES, type NodeType } from './nodeCatalog';
import styles from './WorkflowEditor.module.css';

interface NodePaletteProps {
  nodes: EditorNode[];
  onAdd: (type: NodeType) => void;
}

export function NodePalette({ nodes, onAdd }: NodePaletteProps) {
  const isFull = nodes.length >= MAX_NODES;
  const hasTrigger = nodes.some(({ data }) => NODE_CATALOG[data.nodeType].trigger);
  return (
    <div role="group" aria-label="Add a node" className={styles.palette}>
      {NODE_TYPES.filter((type) => NODE_CATALOG[type].available).map((type) => (
        <button
          key={type}
          type="button"
          disabled={isFull || (hasTrigger && NODE_CATALOG[type].trigger)}
          onClick={() => onAdd(type)}
        >
          + {NODE_CATALOG[type].label}
        </button>
      ))}
      {isFull && <p className="muted">A workflow can have up to {MAX_NODES} nodes.</p>}
    </div>
  );
}
