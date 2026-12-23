import { canConnect, disconnect, type EditorNode, type Graph } from './graph';
import { NODE_CATALOG } from './nodeCatalog';

interface NodePanelProps {
  node: EditorNode;
  graph: Graph;
  readOnly: boolean;
  /** `target` null disconnects the port. */
  onConnect: (port: string, target: string | null) => void;
  onDelete: () => void;
}

/** Details of the selected node. Also connects it without dragging, for keyboard and touch. */
export function NodePanel({ node, graph, readOnly, onConnect, onDelete }: NodePanelProps) {
  const { label, ports } = NODE_CATALOG[node.data.nodeType];
  return (
    <div className="form">
      <div>
        <h2>{label}</h2>
        <p className="muted">
          Id: <code>{node.id}</code>
        </p>
      </div>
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
      <div>
        <h3>Configuration</h3>
        <pre>{JSON.stringify(node.data.config, null, 2)}</pre>
      </div>
      {!readOnly && (
        <button type="button" onClick={onDelete}>
          Delete node
        </button>
      )}
    </div>
  );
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
