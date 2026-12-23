import { Handle, Position, type NodeProps } from '@xyflow/react';
import type { EditorNode } from './graph';
import { NODE_CATALOG } from './nodeCatalog';
import styles from './WorkflowNode.module.css';

export function WorkflowNode({ id, data, selected }: NodeProps<EditorNode>) {
  const { label, trigger, ports } = NODE_CATALOG[data.nodeType];
  return (
    <div className={styles.node} data-selected={selected} data-invalid={data.hasProblems}>
      {!trigger && <Handle type="target" position={Position.Left} />}
      <strong>{label}</strong>
      <span className="muted">{id}</span>
      {data.hasProblems && <span className="error">Needs attention</span>}
      {data.openBranches?.map((port) => (
        <span key={port} className="muted">
          Ends if {port}
        </span>
      ))}
      {ports.map((port, index) => (
        <Handle
          key={port}
          id={port}
          title={port}
          type="source"
          position={Position.Right}
          style={{ top: `${((index + 1) * 100) / (ports.length + 1)}%` }}
        />
      ))}
    </div>
  );
}
