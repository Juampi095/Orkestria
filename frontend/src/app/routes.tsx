import type { RouteObject } from 'react-router';
import { LoginPage } from '../features/auth/LoginPage';
import { RequireSession } from '../features/auth/RequireSession';
import { WorkflowsPage } from '../features/workflows/WorkflowsPage';
import { AppLayout } from '../features/workspaces/AppLayout';
import { ErrorPage } from './ErrorPage';

export const routes: RouteObject[] = [
  {
    ErrorBoundary: ErrorPage,
    children: [
      { path: '/login', Component: LoginPage },
      {
        Component: RequireSession,
        children: [
          { path: '/', Component: AppLayout },
          {
            path: '/w/:workspaceId',
            Component: AppLayout,
            children: [{ index: true, Component: WorkflowsPage }],
          },
        ],
      },
    ],
  },
];
