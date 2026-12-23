import type { components } from '../api/schema.gen';
import { stubApi, type Handlers } from './fakeApi';
import { renderApp } from './renderApp';

type Schemas = components['schemas'];

export function workflow(overrides: Partial<Schemas['Workflow']> = {}): Schemas['Workflow'] {
  return {
    id: 'wf-1',
    workspace_id: 'ws-1',
    name: 'Lead intake',
    description: '',
    status: 'ACTIVE',
    published_version_id: null,
    created_by: 'u-1',
    created_at: '2026-12-01T10:00:00Z',
    updated_at: '2026-12-02T10:00:00Z',
    ...overrides,
  };
}

export function version(overrides: Partial<Schemas['Version']> = {}): Schemas['Version'] {
  return {
    id: 'v-1',
    workflow_id: 'wf-1',
    version_number: 1,
    definition: { schema_version: '1.0', nodes: [], edges: [] },
    created_by: 'u-1',
    created_at: '2026-12-01T10:00:00Z',
    published_at: null,
    ...overrides,
  };
}

/** Opens the app at a page of workspace `ws-1`, as a member with that role. */
export function openWorkspaceAs(role: Schemas['Role'], path: string, handlers: Handlers) {
  const calls = stubApi({
    'GET /api/v1/auth/me': () =>
      Response.json({
        user: { id: 'u-1', email: 'ana@example.com' },
        workspaces: [{ id: 'ws-1', name: 'Acme', role }],
      }),
    ...handlers,
  });
  return { calls, router: renderApp(path) };
}
