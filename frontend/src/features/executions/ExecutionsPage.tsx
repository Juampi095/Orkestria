import { useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { ActionButton } from '../../components/ActionButton';
import { ErrorNotice } from '../../components/ErrorNotice';
import { formatDateTime, formatDuration } from '../../lib/time';
import { useWorkflow } from '../workflows/queries';
import { StatusBadge } from '../workflows/StatusBadge';
import { WorkflowFallback } from '../workflows/WorkflowFallback';
import { useWorkspace } from '../workspaces/useWorkspace';
import { executionPath, workflowPath } from '../workspaces/workspacePath';
import { ExecutionStatusBadge } from './ExecutionStatusBadge';
import styles from './executions.module.css';
import { useExecutions, type ExecutionStatus, type ExecutionSummary } from './queries';
import { RunWorkflowButton } from './RunWorkflowButton';
import { STATUS_LABELS } from './statusLabels';

const STATUSES: ExecutionStatus[] = [
  'QUEUED',
  'RUNNING',
  'CANCEL_REQUESTED',
  'SUCCEEDED',
  'FAILED',
  'CANCELLED',
];

export function ExecutionsPage() {
  const workspace = useWorkspace();
  const { workflowId = '' } = useParams();
  // En la URL: el Atrás del navegador conserva el filtro.
  const [search, setSearch] = useSearchParams();
  const status = STATUSES.find((candidate) => candidate === search.get('status'));
  const { data, error, refetch } = useWorkflow(workspace.id, workflowId);

  if (!data) return <WorkflowFallback error={error} onRetry={() => void refetch()} />;
  const { workflow, published_version: publishedVersion } = data;

  return (
    <div className={styles.page}>
      <title>{`Executions · ${workflow.name} · Orkestria`}</title>
      <div className={styles.heading}>
        <h1>Executions</h1>
        <p>
          <Link to={workflowPath(workspace.id, workflow.id)}>{workflow.name}</Link>{' '}
          <StatusBadge status={workflow.status} />
        </p>
        <div className="actions">
          <select
            aria-label="Status"
            value={status ?? ''}
            onChange={({ target }) =>
              setSearch(target.value ? { status: target.value } : {}, { replace: true })
            }
          >
            <option value="">All statuses</option>
            {STATUSES.map((value) => (
              <option key={value} value={value}>
                {STATUS_LABELS[value]}
              </option>
            ))}
          </select>
          <RunWorkflowButton workflow={workflow} publishedVersion={publishedVersion} />
        </div>
      </div>
      <ExecutionList workflowId={workflow.id} status={status} />
    </div>
  );
}

interface ExecutionListProps {
  workflowId: string;
  status: ExecutionStatus | undefined;
}

function ExecutionList({ workflowId, status }: ExecutionListProps) {
  const workspace = useWorkspace();
  const {
    data,
    error,
    refetch,
    hasNextPage,
    fetchNextPage,
    isFetchingNextPage,
    isFetchNextPageError,
    isRefetchError,
  } = useExecutions(workspace.id, workflowId, status);

  // Aparte de isFetching, que también cuenta el polling: bloquearía los botones cada 2 s.
  const [isRefreshing, setIsRefreshing] = useState(false);
  const refresh = async () => {
    setIsRefreshing(true);
    await refetch();
    setIsRefreshing(false);
  };

  if (!data) {
    return error ? (
      <ErrorNotice
        title="Could not load the executions"
        error={error}
        onRetry={() => void refetch()}
      />
    ) : (
      <p role="status">Loading…</p>
    );
  }

  const executions = data.pages.flatMap((page) => page.items);
  return (
    <>
      {executions.length === 0 ? (
        <div className="notice">
          <h2>{status ? 'No executions with this status' : 'No executions yet'}</h2>
          {!status && <p>They appear here when the workflow runs.</p>}
        </div>
      ) : (
        <ul className={styles.list}>
          {executions.map((execution) => (
            <ExecutionItem key={execution.id} execution={execution} />
          ))}
        </ul>
      )}
      {(isFetchNextPageError || isRefetchError) && (
        <p role="alert" className="error">
          {isFetchNextPageError
            ? 'Could not load more executions.'
            : 'Could not refresh the list. It may be out of date.'}
        </p>
      )}
      <div className="actions">
        {/* Las que llegan por webhook no avisan: con todo terminado, no hay polling. */}
        <ActionButton
          unavailable={isRefreshing || isFetchingNextPage}
          onClick={() => void refresh()}
        >
          Refresh
        </ActionButton>
        {/* Sigue ahí después de la última página: si desapareciera, se perdería el foco. */}
        {(hasNextPage || data.pages.length > 1) && (
          <ActionButton
            unavailable={!hasNextPage || isRefreshing || isFetchingNextPage}
            onClick={() => void fetchNextPage()}
          >
            {isFetchingNextPage ? 'Loading…' : hasNextPage ? 'Load more' : 'No more executions'}
          </ActionButton>
        )}
      </div>
    </>
  );
}

function ExecutionItem({ execution }: { execution: ExecutionSummary }) {
  const workspace = useWorkspace();
  const { id, status, trigger_type: trigger, created_at: createdAt } = execution;
  const { started_at: startedAt, finished_at: finishedAt } = execution;
  return (
    <li className={styles.item}>
      <Link to={executionPath(workspace.id, id)}>
        <time dateTime={createdAt}>{formatDateTime(createdAt, 'medium')}</time>
      </Link>
      <ExecutionStatusBadge status={status} />
      <span className="muted">
        {trigger === 'manual' ? 'Manual' : 'Webhook'}
        {startedAt && finishedAt && ` · took ${formatDuration(startedAt, finishedAt)}`}
      </span>
    </li>
  );
}
