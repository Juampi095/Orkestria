import type { RouteObject } from 'react-router';
import { LoginPage } from '../features/auth/LoginPage';
import { RequireSession } from '../features/auth/RequireSession';
import { ExecutionPage } from '../features/executions/ExecutionPage';
import { ExecutionsPage } from '../features/executions/ExecutionsPage';
import { WorkflowsPage } from '../features/workflows/WorkflowsPage';
import { SignOutPage } from '../features/auth/SignOutPage';
import { AppLayout } from '../features/workspaces/AppLayout';
import { ErrorPage } from './ErrorPage';
import { LoadingPage } from './LoadingPage';

export const routes: RouteObject[] = [
  {
    ErrorBoundary: ErrorPage,
    HydrateFallback: LoadingPage,
    children: [
      { path: '/login', Component: LoginPage },
      { path: '/logout', Component: SignOutPage },
      {
        Component: RequireSession,
        children: [
          { path: '/', Component: AppLayout },
          {
            path: '/w/:workspaceId',
            Component: AppLayout,
            children: [
              { index: true, Component: WorkflowsPage },
              { path: 'workflows/:workflowId/executions', Component: ExecutionsPage },
              { path: 'executions/:executionId', Component: ExecutionPage },
              {
                path: 'workflows/:workflowId',
                // Aparte del bundle principal: React Flow solo hace falta en el editor.
                lazy: async () => {
                  const { WorkflowEditorPage } =
                    await import('../features/workflow-editor/WorkflowEditorPage');
                  return { Component: WorkflowEditorPage };
                },
              },
            ],
          },
        ],
      },
    ],
  },
];
