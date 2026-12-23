import { useRef } from 'react';
import { Link, useParams } from 'react-router';
import { ApiError, isNotFound } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { ErrorNotice } from '../../components/ErrorNotice';
import { formatDateTime, formatDuration, formatTime } from '../../lib/time';
import { NODE_CATALOG, type NodeType } from '../workflow-editor/nodeCatalog';
import { canEditWorkflows } from '../workflows/permissions';
import { useWorkflow } from '../workflows/queries';
import { useWorkspace } from '../workspaces/useWorkspace';
import { executionsPath, workflowPath, workspacePath } from '../workspaces/workspacePath';
import { describeEvent } from './describeEvent';
import styles from './executions.module.css';
import { ExecutionStatusBadge } from './ExecutionStatusBadge';
import { JsonDetails } from './JsonDetails';
import {
  useCancelExecution,
  useExecution,
  type Execution,
  type ExecutionEvent,
  type NodeExecution,
} from './queries';

export function ExecutionPage() {
  const workspace = useWorkspace();
  const { executionId = '' } = useParams();
  const { data, error, refetch } = useExecution(workspace.id, executionId);

  if (!data) {
    if (!error) return <p role="status">Loading…</p>;
    if (isNotFound(error)) {
      return (
        <div className="notice">
          <h1>Execution not found</h1>
          <p>It does not exist in this workspace.</p>
          <Link to={workspacePath(workspace.id)}>Go to the workflows</Link>
        </div>
      );
    }
    return (
      <ErrorNotice
        title="Could not load the execution"
        error={error}
        onRetry={() => void refetch()}
      />
    );
  }

  const { execution, nodes, events } = data;
  return (
    <div className={styles.page}>
      <title>{`Execution · ${workspace.name} · Orkestria`}</title>
      <Heading key={execution.id} execution={execution} />
      {error && (
        <p role="alert" className="error">
          Could not refresh this page. It may be out of date.
        </p>
      )}
      <Facts execution={execution} />
      <JsonDetails label="Input" value={execution.trigger_payload} />
      {execution.status === 'SUCCEEDED' && (
        <JsonDetails label="Final output" value={execution.final_output} />
      )}
      <section className={styles.section} aria-labelledby="nodes">
        <h2 id="nodes">Nodes</h2>
        <ol className={styles.list}>
          {nodes.map((node) => (
            <NodeItem key={node.id} node={node} />
          ))}
        </ol>
      </section>
      <Timeline events={events} />
    </div>
  );
}

function Heading({ execution }: { execution: Execution }) {
  const workspace = useWorkspace();
  const cancel = useCancelExecution(workspace.id, execution.id);
  const status = useRef<HTMLParagraphElement>(null);
  const canCancel =
    canEditWorkflows(workspace.role) &&
    (execution.status === 'QUEUED' || execution.status === 'RUNNING');
  return (
    <>
      <div className={styles.heading}>
        <h1>Execution</h1>
        <p ref={status} role="status" tabIndex={-1}>
          <ExecutionStatusBadge status={execution.status} />
        </p>
        <div className="actions">
          <Link to={executionsPath(workspace.id, execution.workflow_id)} className="button">
            All executions
          </Link>
          {canCancel && (
            <ActionButton
              unavailable={cancel.isPending}
              onClick={() => {
                cancel.mutate();
                // Este botón desaparece al cancelar: el foco pasa a lo que va a cambiar.
                status.current?.focus();
              }}
            >
              {cancel.isPending ? 'Cancelling…' : 'Cancel execution'}
            </ActionButton>
          )}
        </div>
      </div>
      {cancel.error && (
        <p role="alert" className="error">
          {cancelErrorMessage(cancel.error)}
        </p>
      )}
    </>
  );
}

function Facts({ execution }: { execution: Execution }) {
  const workspace = useWorkspace();
  const workflow = useWorkflow(workspace.id, execution.workflow_id).data?.workflow;
  const { created_at: createdAt, started_at: startedAt, finished_at: finishedAt } = execution;
  return (
    <dl className={styles.facts}>
      <dt>Workflow</dt>
      <dd>
        <Link to={workflowPath(workspace.id, execution.workflow_id)}>
          {workflow?.name ?? 'Open workflow'}
        </Link>
      </dd>
      <dt>Trigger</dt>
      <dd>{execution.trigger_type === 'manual' ? 'Manual' : 'Webhook'}</dd>
      <dt>Created</dt>
      <dd>
        <time dateTime={createdAt}>{formatDateTime(createdAt, 'medium')}</time>
      </dd>
      {startedAt && finishedAt && (
        <>
          <dt>Duration</dt>
          <dd>{formatDuration(startedAt, finishedAt)}</dd>
        </>
      )}
      <dt>Id</dt>
      <dd>
        <code>{execution.id}</code>
      </dd>
    </dl>
  );
}

function NodeItem({ node }: { node: NodeExecution }) {
  const { error, started_at: startedAt, finished_at: finishedAt } = node;
  return (
    <li className={styles.node}>
      <div>
        <h3>{nodeLabel(node.node_type)}</h3>
        <code>{node.node_id}</code>
        <ExecutionStatusBadge status={node.status} />
        <span className="muted">
          {node.attempt_count > 1 && `${node.attempt_count} attempts`}
          {node.attempt_count > 1 && startedAt && finishedAt && ' · '}
          {startedAt && finishedAt && formatDuration(startedAt, finishedAt)}
        </span>
      </div>
      {error && (
        <p className="error">
          {error.message} <code>({error.code})</code>
        </p>
      )}
      {error?.details?.body_excerpt && (
        <JsonDetails label="Start of the response" value={error.details.body_excerpt} />
      )}
      {!isEmpty(node.input) && <JsonDetails label="Input" value={node.input} />}
      {node.status === 'SUCCEEDED' && <JsonDetails label="Output" value={node.output} />}
    </li>
  );
}

function Timeline({ events }: { events: ExecutionEvent[] }) {
  return (
    <section className={styles.section} aria-labelledby="timeline">
      <h2 id="timeline">Timeline</h2>
      <ol className={styles.timeline}>
        {events.map((event) => (
          <li key={event.id}>
            <time dateTime={event.occurred_at}>{formatTime(event.occurred_at)}</time>
            {describeEvent(event)}
          </li>
        ))}
      </ol>
    </section>
  );
}

function nodeLabel(type: string): string {
  return type in NODE_CATALOG ? NODE_CATALOG[type as NodeType].label : type;
}

/** `{}` is what the API sends when the node has no input to show. */
function isEmpty(input: unknown): boolean {
  return typeof input === 'object' && input !== null && Object.keys(input).length === 0;
}

function cancelErrorMessage(error: Error): string {
  if (error instanceof ApiError) {
    if (error.code === 'execution_finished') return 'It had already finished.';
    if (error.status === 403) return 'Your role in this workspace does not allow this.';
  }
  return error.message;
}
