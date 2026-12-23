import type { ExecutionStatus, NodeExecution } from './queries';

export const STATUS_LABELS: Record<ExecutionStatus | NodeExecution['status'], string> = {
  QUEUED: 'Queued',
  RUNNING: 'Running',
  RETRY_WAIT: 'Waiting to retry',
  CANCEL_REQUESTED: 'Cancelling',
  SUCCEEDED: 'Succeeded',
  FAILED: 'Failed',
  CANCELLED: 'Cancelled',
};
