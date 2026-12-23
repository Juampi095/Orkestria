import { describe, expect, it } from 'vitest';
import {
  addNode,
  canConnect,
  connect,
  isSameDefinition,
  removeNode,
  toDefinition,
  toGraph,
  type Definition,
} from './graph';

const node = (id: string, type: NonNullable<Definition['nodes']>[number]['type'], x = 0) => ({
  id,
  type,
  config: {},
  position: { x, y: 0 },
});
const edge = (id: string, source: string, target: string, port = 'next') => ({
  id,
  source_node_id: source,
  source_port: port,
  target_node_id: target,
});

// t -> c -(true)-> a ; b queda suelto
const definition: Definition = {
  schema_version: '1.0',
  nodes: [
    node('t', 'trigger.manual'),
    { ...node('c', 'logic.condition', 260), config: { operator: 'exists' } },
    node('a', 'data.transform', 520),
    node('b', 'action.http', 780),
  ],
  edges: [edge('e1', 't', 'c'), edge('e2', 'c', 'a', 'true')],
};

describe('definition mapping', () => {
  it('gives back the same definition', () => {
    expect(toDefinition(toGraph(definition))).toEqual(definition);
  });

  it('leaves out what only the editor knows', () => {
    const graph = toGraph(definition);
    const nodes = graph.nodes.map((n) => ({
      ...n,
      selected: true,
      measured: { width: 1, height: 1 },
      data: { ...n.data, hasProblems: true },
    }));
    expect(toDefinition({ ...graph, nodes })).toEqual(definition);
  });

  it('spreads out nodes that were created without positions', () => {
    const bare = definition.nodes?.map(({ id, type }) => ({ id, type }));
    const { nodes } = toGraph({ ...definition, nodes: bare });
    const places = nodes.map(({ position }) => `${position.x},${position.y}`);
    expect(new Set(places).size).toBe(nodes.length);
  });

  it('ignores key order when comparing, but not values or array order', () => {
    const withConfig = (config: Record<string, unknown>): Definition => ({
      schema_version: '1.0',
      nodes: [{ id: 'n', type: 'action.http', config }],
    });
    const base = withConfig({ url: 'u', headers: { a: 1, b: [1, 2] } });
    expect(isSameDefinition(base, withConfig({ headers: { b: [1, 2], a: 1 }, url: 'u' }))).toBe(
      true,
    );
    expect(isSameDefinition(base, withConfig({ headers: { b: [2, 1], a: 1 }, url: 'u' }))).toBe(
      false,
    );
  });
});

describe('connections', () => {
  it.each([
    ['a free port to a free node', 'a', 'next', 'b', true],
    ['the other branch of a condition', 'c', 'false', 'b', true],
    ['a port already in use', 'c', 'true', 'b', false],
    ['a node that already has an input', 'b', 'next', 'a', false],
    ['a trigger', 'a', 'next', 't', false],
    ['itself', 'b', 'next', 'b', false],
    ['a node that does not exist', 'a', 'next', 'nope', false],
  ])('to %s', (_, source, sourceHandle, target, allowed) => {
    expect(canConnect({ source, sourceHandle, target }, toGraph(definition))).toBe(allowed);
  });

  it('cannot close a cycle', () => {
    const loose = toGraph({
      ...definition,
      edges: [edge('e1', 'c', 'a', 'true'), edge('e2', 'a', 'b')],
    });
    expect(canConnect({ source: 'b', sourceHandle: 'next', target: 'c' }, loose)).toBe(false);
  });

  it('does not hang on a stored draft that has a cycle', () => {
    const cyclic = toGraph({
      ...definition,
      edges: [edge('e1', 'a', 'b'), edge('e2', 'b', 'a')],
    });
    expect(canConnect({ source: 'b', sourceHandle: 'other', target: 'c' }, cyclic)).toBe(true);
  });
});

describe('editing', () => {
  it('gives new nodes and edges ids that are not in use', () => {
    let graph = toGraph({ schema_version: '1.0', nodes: [node('http_7', 'action.http')] });
    graph = addNode(graph, 'action.http');
    expect(graph.nodes.map(({ id }) => id)).toEqual(['http_7', 'http_8']);

    graph = connect(graph, { source: 'http_7', sourceHandle: 'next', target: 'http_8' });
    expect(graph.edges.map(({ id }) => id)).toEqual(['edge_1']);
  });

  it('never places a new node on top of another', () => {
    let graph = toGraph(definition);
    for (let i = 0; i < 6; i++) {
      graph = { ...graph, nodes: graph.nodes.map((n) => ({ ...n, selected: n.id === 't' })) };
      graph = addNode(graph, 'data.transform');
    }
    const places = graph.nodes.map(({ position }) => `${position.x},${position.y}`);
    expect(new Set(places).size).toBe(graph.nodes.length);
  });

  it('removes the edges of a deleted node', () => {
    const graph = removeNode(toGraph(definition), 'c');
    expect(graph.nodes.map(({ id }) => id)).toEqual(['t', 'a', 'b']);
    expect(graph.edges).toEqual([]);
  });
});
