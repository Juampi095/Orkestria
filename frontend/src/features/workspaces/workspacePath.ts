export function workspacePath(workspaceId: string): string {
  return `/w/${encodeURIComponent(workspaceId)}`;
}

export function workflowPath(workspaceId: string, workflowId: string): string {
  return `${workspacePath(workspaceId)}/workflows/${encodeURIComponent(workflowId)}`;
}

export function executionsPath(workspaceId: string, workflowId: string): string {
  return `${workflowPath(workspaceId, workflowId)}/executions`;
}

export function executionPath(workspaceId: string, executionId: string): string {
  return `${workspacePath(workspaceId)}/executions/${encodeURIComponent(executionId)}`;
}
