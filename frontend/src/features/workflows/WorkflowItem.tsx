import { useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { Link } from 'react-router';
import { ApiError } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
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

  const link = useRef<HTMLAnchorElement>(null);

  const archive = () =>
    lifecycle.mutate('archive', {
      onSettled: () => {
        // El diálogo devuelve el foco al botón Archive, que desaparece al archivar.
        // Hay que cerrarlo antes: mientras está abierto, nada afuera puede recibir foco.
        flushSync(() => setConfirmingArchive(false));
        link.current?.focus();
      },
    });

  return (
    <li className={styles.item}>
      <div className={styles.summary}>
        <div className={styles.title}>
          <h2>
            <Link ref={link} to={workflowPath(workspace.id, workflow.id)}>
              {name}
            </Link>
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
        {/* Un solo botón para las dos acciones: así conserva el foco al cambiar de estado. */}
        {canEdit && (status === 'ACTIVE' || status === 'PAUSED') && (
          <ActionButton
            aria-label={`${status === 'ACTIVE' ? 'Pause' : 'Resume'} ${name}`}
            unavailable={lifecycle.isPending}
            onClick={() => lifecycle.mutate(status === 'ACTIVE' ? 'pause' : 'resume')}
          >
            {status === 'ACTIVE' ? 'Pause' : 'Resume'}
          </ActionButton>
        )}
        {canArchiveWorkflows(workspace.role) && status !== 'ARCHIVED' && (
          <ActionButton
            aria-label={`Archive ${name}`}
            unavailable={lifecycle.isPending}
            onClick={() => setConfirmingArchive(true)}
          >
            Archive
          </ActionButton>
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
              <ActionButton className="danger" unavailable={lifecycle.isPending} onClick={archive}>
                {lifecycle.isPending ? 'Archiving…' : 'Archive'}
              </ActionButton>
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
