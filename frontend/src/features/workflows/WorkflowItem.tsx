import { useState } from 'react';
import { Link } from 'react-router';
import { ApiError } from '../../api/errors';
import { Dialog } from '../../components/Dialog';
import { formatDateTime } from '../../lib/time';
import type { Workspace } from '../workspaces/useWorkspace';
import { executionsPath, workflowPath } from '../workspaces/workspacePath';
import { canArchiveWorkflows, canEditWorkflows } from './permissions';
import { useWorkflowLifecycle, type Workflow } from './queries';
import { StatusBadge } from './StatusBadge';
import styles from './WorkflowItem.module.css';

interface WorkflowItemProps {
  workspace: Workspace;
  workflow: Workflow;
}

export function WorkflowItem({ workspace, workflow }: WorkflowItemProps) {
  const { name, description, status, updated_at: updatedAt } = workflow;
  const [confirmingArchive, setConfirmingArchive] = useState(false);
  const lifecycle = useWorkflowLifecycle(workspace.id, workflow.id);
  const canEdit = canEditWorkflows(workspace.role);

  const archive = () =>
    lifecycle.mutate('archive', { onSettled: () => setConfirmingArchive(false) });

  return (
    <li className={styles.item}>
      <div className={styles.summary}>
        <div className={styles.title}>
          <h2>
            <Link to={workflowPath(workspace.id, workflow.id)}>{name}</Link>
          </h2>
          <StatusBadge status={status} />
        </div>
        {description && <p className={styles.description}>{description}</p>}
        <p className="muted">
          Edited <time dateTime={updatedAt}>{formatDateTime(updatedAt)}</time>
        </p>
        {lifecycle.error && (
          <p role="alert" className="error">
            {lifecycleErrorMessage(lifecycle.error)}
          </p>
        )}
      </div>
      <div className="actions">
        <Link
          to={executionsPath(workspace.id, workflow.id)}
          className="button"
          aria-label={`Executions of ${name}`}
        >
          Executions
        </Link>
        {canEdit && status === 'ACTIVE' && (
          <button
            type="button"
            aria-label={`Pause ${name}`}
            disabled={lifecycle.isPending}
            onClick={() => lifecycle.mutate('pause')}
          >
            Pause
          </button>
        )}
        {canEdit && status === 'PAUSED' && (
          <button
            type="button"
            aria-label={`Resume ${name}`}
            disabled={lifecycle.isPending}
            onClick={() => lifecycle.mutate('resume')}
          >
            Resume
          </button>
        )}
        {canArchiveWorkflows(workspace.role) && status !== 'ARCHIVED' && (
          <button
            type="button"
            aria-label={`Archive ${name}`}
            disabled={lifecycle.isPending}
            onClick={() => setConfirmingArchive(true)}
          >
            Archive
          </button>
        )}
      </div>
      {confirmingArchive && (
        <Dialog title={`Archive ${name}?`} onCancel={() => setConfirmingArchive(false)}>
          <div className="form">
            <p>
              It will stop accepting executions and become read-only. This cannot be undone. Its
              versions and execution history are kept.
            </p>
            <div className="actions">
              <button type="button" onClick={() => setConfirmingArchive(false)}>
                Cancel
              </button>
              <button
                type="button"
                className="danger"
                disabled={lifecycle.isPending}
                onClick={archive}
              >
                {lifecycle.isPending ? 'Archiving…' : 'Archive'}
              </button>
            </div>
          </div>
        </Dialog>
      )}
    </li>
  );
}

function lifecycleErrorMessage(error: Error): string {
  if (error instanceof ApiError) {
    if (error.status === 409) return 'Its status had already changed. Check it and try again.';
    if (error.status === 403) return 'Your role in this workspace does not allow this.';
  }
  return error.message;
}
