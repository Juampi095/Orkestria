import type { components } from '../../api/schema.gen';

export type NodeType = NonNullable<components['schemas']['Definition']['nodes']>[number]['type'];

interface NodeKind {
  label: string;
  /** Prefix of the ids given to new nodes: users see them when they reference an output. */
  idPrefix: string;
  trigger: boolean;
  ports: string[];
  /** False while the engine cannot run it. */
  available: boolean;
}

const step = { trigger: false, ports: ['next'], available: true };
const trigger = { ...step, trigger: true };

// Debe coincidir con nodeSpecs del backend (internal/domain/workflow/nodes.go).
export const NODE_CATALOG: Record<NodeType, NodeKind> = {
  'trigger.manual': { ...trigger, label: 'Manual trigger', idPrefix: 'trigger' },
  'trigger.webhook': { ...trigger, label: 'Webhook trigger', idPrefix: 'trigger' },
  'action.http': { ...step, label: 'HTTP request', idPrefix: 'http' },
  'data.transform': { ...step, label: 'Transform data', idPrefix: 'transform' },
  'logic.condition': {
    ...step,
    label: 'Condition',
    idPrefix: 'condition',
    ports: ['true', 'false'],
  },
  // Sin runner hasta el Milestone 4: se muestran si ya están en la definición,
  // pero no se ofrecen, porque la ejecución fallaría.
  'ai.classify': { ...step, label: 'AI classify', idPrefix: 'classify', available: false },
  'ai.extract': { ...step, label: 'AI extract', idPrefix: 'extract', available: false },
};

export const NODE_TYPES = Object.keys(NODE_CATALOG) as NodeType[];
