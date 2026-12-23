import { isObject } from './config/expression';
import type { NodeType } from './nodeCatalog';

// Salida de cada tipo de nodo (spec §4). La de data.transform depende de su config.
const FIXED_PATHS: Record<Exclude<NodeType, 'data.transform'>, string[]> = {
  'trigger.manual': ['/payload', '/received_at', '/trigger_type'],
  'trigger.webhook': ['/body', '/query', '/headers', '/received_at'],
  'action.http': ['/body', '/status_code', '/headers'],
  'logic.condition': ['/matched'],
  'ai.classify': ['/category', '/confidence', '/rationale'],
  'ai.extract': ['/data', '/missing_fields'],
};

/** JSON Pointers to suggest when referencing the output of a node. */
export function outputPaths(nodeType: NodeType, config: Record<string, unknown>): string[] {
  if (nodeType !== 'data.transform') return FIXED_PATHS[nodeType];
  if (!isObject(config.fields)) return [];
  return Object.keys(config.fields).map((name) => `/${escapePointer(name)}`);
}

// RFC 6901: primero "~", para no volver a escapar el que agrega "/".
function escapePointer(name: string): string {
  return name.replaceAll('~', '~0').replaceAll('/', '~1');
}
