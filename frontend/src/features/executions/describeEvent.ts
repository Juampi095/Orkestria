import { formatTime } from '../../lib/time';
import type { ExecutionEvent } from './queries';

/** One line of the timeline. The payload fields are the ones the engine writes (ADR-014). */
export function describeEvent({ type, payload }: Pick<ExecutionEvent, 'type' | 'payload'>): string {
  const field = (name: string) => (name in payload ? String(payload[name]) : '');
  const node = field('node_id');
  const attempt = field('attempt') === '1' ? '' : ` (attempt ${field('attempt')})`;
  switch (type) {
    case 'execution.queued':
      return field('trigger_type') === 'webhook' ? 'Queued by the webhook' : 'Queued by hand';
    case 'execution.started':
      return 'Execution started';
    case 'execution.succeeded':
      return 'Execution succeeded';
    case 'execution.failed':
      return 'Execution failed';
    case 'execution.cancel_requested':
      return 'Cancellation requested';
    case 'execution.cancelled':
      return 'Execution cancelled';
    case 'node.queued':
      return `${node} queued`;
    case 'node.started':
      return `${node} started${attempt}`;
    case 'node.succeeded':
      return `${node} succeeded`;
    case 'node.retry_scheduled':
      return `${node} failed with ${field('error_code')}, next attempt at ${formatTime(field('retry_at'))}`;
    case 'node.lease_expired':
      return `${node} was interrupted: its worker stopped responding`;
    case 'node.failed':
      return `${node} failed with ${field('error_code')}`;
    case 'node.cancelled':
      return `${node} cancelled`;
    default:
      // Un tipo que se agregue al motor se ve igual, aunque sin traducir.
      return node ? `${node}: ${type}` : type;
  }
}
