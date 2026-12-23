export function workspacePath(workspaceId: string): string {
  return `/w/${encodeURIComponent(workspaceId)}`;
}

export function workflowPath(workspaceId: string, workflowId: string): string {
  return `${workspacePath(workspaceId)}/workflows/${encodeURIComponent(workflowId)}`;
}
