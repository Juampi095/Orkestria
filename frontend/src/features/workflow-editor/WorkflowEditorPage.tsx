import { Link, useParams } from 'react-router';
import { ApiError } from '../../api/errors';
import { ErrorNotice } from '../../components/ErrorNotice';
import { useCurrentUser } from '../auth/queries';
import { useWorkspace } from '../workspaces/useWorkspace';
import { workspacePath } from '../workspaces/workspacePath';
import { useWorkflow } from './queries';
import { WorkflowEditor } from './WorkflowEditor';

export function WorkflowEditorPage() {
  const workspace = useWorkspace();
  const { workflowId = '' } = useParams();
  const { data, error, refetch } = useWorkflow(workspace.id, workflowId);
  // AppLayout no muestra ninguna página hasta tenerlo.
  const user = useCurrentUser().data?.user;

  if (data && user) {
    return (
      <WorkflowEditor
        key={data.workflow.id}
        userId={user.id}
        workflow={data.workflow}
        latestVersion={data.latest_version}
        publishedVersion={data.published_version}
      />
    );
  }
  if (!error) return <p role="status">Loading…</p>;
  // Un id mal formado en la URL responde 400: para quien lo abre es lo mismo.
  if (error instanceof ApiError && (error.status === 404 || error.status === 400)) {
    return (
      <div className="notice">
        <h1>Workflow not found</h1>
        <p>It does not exist in this workspace.</p>
        <Link to={workspacePath(workspace.id)}>Go to the workflows</Link>
      </div>
    );
  }
  return (
    <ErrorNotice title="Could not load the workflow" error={error} onRetry={() => void refetch()} />
  );
}
