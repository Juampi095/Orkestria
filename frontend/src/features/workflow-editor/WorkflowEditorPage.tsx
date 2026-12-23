import { useParams } from 'react-router';
import { useCurrentUser } from '../auth/queries';
import { useWorkspace } from '../workspaces/useWorkspace';
import { useWorkflow } from '../workflows/queries';
import { WorkflowFallback } from '../workflows/WorkflowFallback';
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
  return <WorkflowFallback error={error} onRetry={() => void refetch()} />;
}
