import { WebhookSettings } from '../webhooks/WebhookSettings';
import { ConfigForm } from './config/ConfigForm';
import { ReferenceContext, type ReferenceSource } from './config/ReferenceContext';
import { ancestors, canConnect, disconnect, type EditorNode, type Graph } from './graph';
import { NODE_CATALOG } from './nodeCatalog';
import { outputPaths } from './outputs';

interface NodePanelProps {
  workflowId: string;
  node: EditorNode;
  graph: Graph;
  readOnly: boolean;
  /** `target` null disconnects the port. */
  onConnect: (port: string, target: string | null) => void;
  onConfigChange: (config: Record<string, unknown>) => void;
  onDelete: () => void;
}

/** Details of the selected node. Also connects it without dragging, for keyboard and touch. */
export function NodePanel({
  workflowId,
  node,
  graph,
  readOnly,
  onConnect,
  onConfigChange,
  onDelete,
}: NodePanelProps) {
  const { nodeType, config } = node.data;
  const { label, ports } = NODE_CATALOG[nodeType];
  return (
    <div className="form">
      <div>
        <h2>{label}</h2>
        <p className="muted">
          Id: <code>{node.id}</code>
        </p>
      </div>
      <ReferenceContext value={referenceSources(graph, node.id)}>
        <ConfigForm
          nodeType={nodeType}
          config={config}
          readOnly={readOnly}
          onChange={onConfigChange}
        />
      </ReferenceContext>
      {nodeType === 'trigger.webhook' && (
        <WebhookSettings workflowId={workflowId} readOnly={readOnly} />
      )}
      {ports.map((port) => (
        <label key={port} className="field">
          {port === 'next' ? 'Then go to' : `If ${port}, go to`}
          <select
            value={targetOf(graph, node.id, port)}
            disabled={readOnly}
            onChange={(event) => onConnect(port, event.target.value || null)}
          >
            <option value="">Nothing (ends here)</option>
            {targetOptions(graph, node.id, port).map(({ id, data }) => (
              <option key={id} value={id}>
                {NODE_CATALOG[data.nodeType].label} ({id})
              </option>
            ))}
          </select>
        </label>
      ))}
      {!readOnly && (
        <button type="button" onClick={onDelete}>
          Delete node
        </button>
      )}
    </div>
  );
}

function referenceSources(graph: Graph, nodeId: string): ReferenceSource[] {
  return ancestors(nodeId, graph.edges).flatMap((id) => {
    const source = graph.nodes.find((node) => node.id === id);
    if (!source) return [];
    const { nodeType, config } = source.data;
    return { nodeId: id, nodeType, paths: outputPaths(nodeType, config) };
  });
}

function targetOf(graph: Graph, source: string, port: string): string {
  return (
    graph.edges.find((edge) => edge.source === source && edge.sourceHandle === port)?.target ?? ''
  );
}

/** The current target plus every node the port could connect to instead. */
function targetOptions(graph: Graph, source: string, port: string): EditorNode[] {
  const current = targetOf(graph, source, port);
  const withoutCurrent = disconnect(graph, source, port);
  return graph.nodes.filter(
    ({ id }) =>
      id === current || canConnect({ source, sourceHandle: port, target: id }, withoutCurrent),
  );
}
