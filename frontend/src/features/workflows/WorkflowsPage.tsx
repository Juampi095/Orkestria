import { useState } from 'react';
import { ActionButton } from '../../components/ActionButton';
import { ErrorNotice } from '../../components/ErrorNotice';
import { useWorkspace } from '../workspaces/useWorkspace';
import { CreateWorkflowDialog } from './CreateWorkflowDialog';
import { canEditWorkflows } from './permissions';
import { useWorkflows } from './queries';
import { WorkflowItem } from './WorkflowItem';
import styles from './WorkflowsPage.module.css';

export function WorkflowsPage() {
  const workspace = useWorkspace();
  const [creating, setCreating] = useState(false);
  const canCreate = canEditWorkflows(workspace.role);

  return (
    <div className={styles.page}>
      <title>{`Workflows · ${workspace.name} · Orkestria`}</title>
      <div className={styles.heading}>
        <h1>Workflows</h1>
        {canCreate && (
          <button type="button" className="primary" onClick={() => setCreating(true)}>
            New workflow
          </button>
        )}
      </div>
      <WorkflowList />
      {creating && (
        <CreateWorkflowDialog workspaceId={workspace.id} onClose={() => setCreating(false)} />
      )}
    </div>
  );
}

function WorkflowList() {
  const workspace = useWorkspace();
  const {
    data,
    error,
    refetch,
    hasNextPage,
    fetchNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
  } = useWorkflows(workspace.id);

  if (!data) {
    return error ? (
      <ErrorNotice
        title="Could not load the workflows"
        error={error}
        onRetry={() => void refetch()}
      />
    ) : (
      <p role="status">Loading…</p>
    );
  }

  const workflows = data.pages.flatMap((page) => page.items);
  if (workflows.length === 0) {
    return (
      <div className="notice">
        <h2>No workflows yet</h2>
        <p>
          {canEditWorkflows(workspace.role)
            ? 'Create the first one to automate a process.'
            : 'They will appear here when an owner or editor creates them.'}
        </p>
      </div>
    );
  }

  return (
    <>
      <ul className={styles.list}>
        {workflows.map((workflow) => (
          <WorkflowItem key={workflow.id} workspace={workspace} workflow={workflow} />
        ))}
      </ul>
      {isFetchNextPageError && (
        <p role="alert" className="error">
          Could not load more workflows.
        </p>
      )}
      {/* Sigue ahí después de la última página: si desapareciera, se perdería el foco. */}
      {(hasNextPage || data.pages.length > 1) && (
        <ActionButton
          unavailable={!hasNextPage || isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {isFetchingNextPage ? 'Loading…' : hasNextPage ? 'Load more' : 'No more workflows'}
        </ActionButton>
      )}
    </>
  );
}
