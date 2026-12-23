import { QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { startSession } from '../api/session';
import { createQueryClient } from '../app/queryClient';
import { routes } from '../app/routes';

/** Renders the whole app at a URL, with its real routes and query settings. */
export function renderApp(path = '/') {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(
    <QueryClientProvider client={createQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

export function inMinutes(minutes: number): string {
  return new Date(Date.now() + minutes * 60_000).toISOString();
}

export function signIn() {
  startSession({ accessToken: 'token-1', expiresAt: inMinutes(30) });
}
