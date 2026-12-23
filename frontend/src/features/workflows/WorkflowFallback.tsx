import { Link } from 'react-router';
import { isNotFound } from '../../api/errors';
import { ErrorNotice } from '../../components/ErrorNotice';
import { useWorkspace } from '../workspaces/useWorkspace';
import { workspacePath } from '../workspaces/workspacePath';

interface WorkflowFallbackProps {
  error: Error | null;
  onRetry: () => void;
}

/** What a page about one workflow shows while it has no data. */
export function WorkflowFallback({ error, onRetry }: WorkflowFallbackProps) {
  const workspace = useWorkspace();
  if (!error) return <p role="status">Loading…</p>;
  if (isNotFound(error)) {
    return (
      <div className="notice">
        <h1>Workflow not found</h1>
        <p>It does not exist in this workspace.</p>
        <Link to={workspacePath(workspace.id)}>Go to the workflows</Link>
      </div>
    );
  }
  return <ErrorNotice title="Could not load the workflow" error={error} onRetry={onRetry} />;
}
