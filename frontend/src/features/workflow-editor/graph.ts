import type { Edge, Node } from '@xyflow/react';
import type { components } from '../../api/schema.gen';
import { NODE_CATALOG, type NodeType } from './nodeCatalog';

export type Definition = components['schemas']['Definition'];

export type EditorNode = Node<
  {
    nodeType: NodeType;
    config: Record<string, unknown>;
    // Solo para mostrar: nunca forman parte de la definición.
    hasProblems?: boolean;
    openBranches?: string[];
  },
  'workflow'
>;
export type EditorEdge = Edge;

export interface Graph {
  nodes: EditorNode[];
  edges: EditorEdge[];
}

interface Link {
  source: string;
  sourceHandle?: string | null;
  target: string;
}

export const MAX_NODES = 25;
const COLUMN_WIDTH = 260;
const ROW_HEIGHT = 120;

// --- Definición del API <-> grafo de React Flow ---

export function toGraph(definition: Definition): Graph {
  const nodes = (definition.nodes ?? []).map(({ id, type, config, position }): EditorNode => ({
    id,
    type: 'workflow',
    position: { x: position?.x ?? 0, y: position?.y ?? 0 },
    data: { nodeType: type, config: config ?? {} },
  }));
  const edges = (definition.edges ?? []).map((edge) =>
    createEdge(edge.id, {
      source: edge.source_node_id,
      sourceHandle: edge.source_port,
      target: edge.target_node_id,
    }),
  );
  return { nodes: hasLayout(nodes) ? nodes : arrange(nodes, edges), edges };
}

/** Only what the API knows: selection, sizes and the like stay in the editor. */
export function toDefinition({ nodes, edges }: Graph): Definition {
  return {
    schema_version: '1.0',
    nodes: nodes.map(({ id, position, data }) => ({
      id,
      type: data.nodeType,
      config: data.config,
      position: { x: Math.round(position.x), y: Math.round(position.y) },
    })),
    edges: edges.map(({ id, source, sourceHandle, target }) => ({
      id,
      source_node_id: source,
      source_port: sourceHandle ?? 'next',
      target_node_id: target,
    })),
  };
}

function createEdge(id: string, { source, sourceHandle, target }: Link): EditorEdge {
  const port = sourceHandle ?? 'next';
  return { id, source, sourceHandle: port, target, label: port === 'next' ? undefined : port };
}

// Una definición creada por el API sin posiciones llega con todos los nodos en (0, 0).
function hasLayout(nodes: EditorNode[]): boolean {
  return nodes.length < 2 || nodes.some(({ position }) => position.x !== 0 || position.y !== 0);
}

function arrange(nodes: EditorNode[], edges: EditorEdge[]): EditorNode[] {
  const rowsUsed = new Map<number, number>();
  return nodes.map((node) => {
    const column = ancestors(node.id, edges).length;
    const row = rowsUsed.get(column) ?? 0;
    rowsUsed.set(column, row + 1);
    return { ...node, position: { x: column * COLUMN_WIDTH, y: row * ROW_HEIGHT } };
  });
}

// --- Reglas del grafo ---

/** Nodes that run before this one, nearest first. Safe on drafts that contain cycles. */
export function ancestors(nodeId: string, edges: EditorEdge[]): string[] {
  const parents = new Map(edges.map(({ source, target }) => [target, source]));
  const found: string[] = [];
  let parent = parents.get(nodeId);
  while (parent !== undefined && !found.includes(parent)) {
    found.push(parent);
    parent = parents.get(parent);
  }
  return found;
}

/**
 * Whether the edge can exist: one per output port, one per input (no joins), none
 * into a trigger and no cycles (spec §3.1). The API validates it again on publish.
 */
export function canConnect({ source, sourceHandle, target }: Link, { nodes, edges }: Graph) {
  const targetNode = nodes.find(({ id }) => id === target);
  if (!targetNode || NODE_CATALOG[targetNode.data.nodeType].trigger) return false;
  if (edges.some((edge) => edge.target === target)) return false;
  if (edges.some((edge) => edge.source === source && edge.sourceHandle === sourceHandle)) {
    return false;
  }
  return source !== target && !ancestors(source, edges).includes(target);
}

/**
 * Branches of a condition that lead nowhere. It is valid (the workflow just ends
 * there, spec §17), but often an oversight.
 */
export function openBranches({ id, data }: EditorNode, edges: EditorEdge[]): string[] {
  const { ports } = NODE_CATALOG[data.nodeType];
  if (ports.length < 2) return [];
  return ports.filter(
    (port) => !edges.some((edge) => edge.source === id && edge.sourceHandle === port),
  );
}

// --- Operaciones de edición ---

export function connect(graph: Graph, link: Link): Graph {
  if (!canConnect(link, graph)) return graph;
  const id = nextId(
    'edge',
    graph.edges.map((edge) => edge.id),
  );
  return { ...graph, edges: [...graph.edges, createEdge(id, link)] };
}

export function disconnect(graph: Graph, source: string, port: string): Graph {
  return {
    ...graph,
    edges: graph.edges.filter((edge) => edge.source !== source || edge.sourceHandle !== port),
  };
}

export function setConfig(graph: Graph, nodeId: string, config: Record<string, unknown>): Graph {
  return {
    ...graph,
    nodes: graph.nodes.map((node) =>
      node.id === nodeId ? { ...node, data: { ...node.data, config } } : node,
    ),
  };
}

/** Removes what is selected, nodes and edges. */
export function removeSelected(graph: Graph): Graph {
  const withoutNodes = graph.nodes
    .filter(({ selected }) => selected)
    .reduce((current, { id }) => removeNode(current, id), graph);
  return { ...withoutNodes, edges: withoutNodes.edges.filter(({ selected }) => !selected) };
}

export function removeNode(graph: Graph, nodeId: string): Graph {
  return {
    nodes: graph.nodes.filter(({ id }) => id !== nodeId),
    edges: graph.edges.filter(({ source, target }) => source !== nodeId && target !== nodeId),
  };
}

export function selectNode(graph: Graph, nodeId: string): Graph {
  return {
    nodes: graph.nodes.map((node) => ({ ...node, selected: node.id === nodeId })),
    edges: graph.edges.map((edge) => ({ ...edge, selected: false })),
  };
}

/** Adds a node next to the selected one (or the last one) and selects it. */
export function addNode(graph: Graph, nodeType: NodeType): Graph {
  const id = nextId(
    NODE_CATALOG[nodeType].idPrefix,
    graph.nodes.map((node) => node.id),
  );
  const anchor = graph.nodes.find((node) => node.selected) ?? graph.nodes.at(-1);
  const node: EditorNode = {
    id,
    type: 'workflow',
    position: anchor ? freePosition(anchor.position, graph.nodes) : { x: 0, y: 0 },
    data: { nodeType, config: NODE_CATALOG[nodeType].initialConfig },
  };
  return selectNode({ ...graph, nodes: [...graph.nodes, node] }, id);
}

function freePosition(anchor: { x: number; y: number }, nodes: EditorNode[]) {
  const position = { x: anchor.x + COLUMN_WIDTH, y: anchor.y };
  const overlaps = () =>
    nodes.some(
      (node) =>
        Math.abs(node.position.x - position.x) < COLUMN_WIDTH &&
        Math.abs(node.position.y - position.y) < ROW_HEIGHT,
    );
  while (overlaps()) position.y += ROW_HEIGHT;
  return position;
}

function nextId(prefix: string, used: string[]): string {
  const numbers = used
    .filter((id) => id.startsWith(`${prefix}_`))
    .map((id) => Number(id.slice(prefix.length + 1)))
    .filter(Number.isSafeInteger);
  return `${prefix}_${Math.max(0, ...numbers) + 1}`;
}
