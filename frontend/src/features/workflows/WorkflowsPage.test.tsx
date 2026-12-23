import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { errorResponse, type Handlers } from '../../test/fakeApi';
import { openWorkspaceAs, version, workflow } from '../../test/fixtures';
import { signIn } from '../../test/renderApp';
import type { Role } from '../workspaces/useWorkspace';
import type { Workflow } from './queries';

const LIST = 'GET /api/v1/workflows';
const CREATE = 'POST /api/v1/workflows';

const page = (items: Workflow[], nextCursor: string | null = null) =>
  Response.json({ items, next_cursor: nextCursor });

const openAs = (role: Role, handlers: Handlers) => openWorkspaceAs(role, '/w/ws-1', handlers);

beforeEach(signIn);

describe('workflow list', () => {
  it('asks for the workspace of the URL and appends the next page', async () => {
    openAs('viewer', {
      [LIST]: (request) => {
        expect(request.headers.get('X-Workspace-ID')).toBe('ws-1');
        return new URL(request.url).searchParams.get('cursor') === 'next'
          ? page([workflow({ id: 'wf-2', name: 'Refunds', status: 'DRAFT' })])
          : page([workflow()], 'next');
      },
    });
    await screen.findByRole('heading', { name: 'Lead intake' });

    fireEvent.click(screen.getByRole('button', { name: 'Load more' }));

    await screen.findByRole('heading', { name: 'Refunds' });
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
    const end = screen.getByRole('button', { name: 'No more workflows' });
    expect(end.getAttribute('aria-disabled')).toBe('true');
  });

  it('keeps what is loaded when the next page fails', async () => {
    openAs('viewer', {
      [LIST]: (request) =>
        new URL(request.url).searchParams.has('cursor')
          ? errorResponse(400, 'invalid_cursor')
          : page([workflow()], 'next'),
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));

    await screen.findByText('Could not load more workflows.');
    expect(screen.getAllByRole('listitem')).toHaveLength(1);
  });

  it('shows an error with a retry', async () => {
    let response = errorResponse(403, 'forbidden');
    openAs('owner', { [LIST]: () => response });
    await screen.findByText('Could not load the workflows');

    response = page([workflow()]);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));

    await screen.findByRole('heading', { name: 'Lead intake' });
  });
});

describe('actions by role and status', () => {
  const all = [
    workflow({ id: '1', name: 'draft', status: 'DRAFT' }),
    workflow({ id: '2', name: 'active', status: 'ACTIVE' }),
    workflow({ id: '3', name: 'paused', status: 'PAUSED' }),
    workflow({ id: '4', name: 'archived', status: 'ARCHIVED' }),
  ];
  const lifecycle = ['Pause active', 'Resume paused'];
  const archive = ['Archive draft', 'Archive active', 'Archive paused'];

  it.each<[Role, string[]]>([
    ['owner', ['New workflow', ...lifecycle, ...archive]],
    ['editor', ['New workflow', ...lifecycle]],
    ['viewer', []],
  ])('offers a %s only what the API allows', async (role, expected) => {
    openAs(role, { [LIST]: () => page(all) });
    await screen.findByRole('heading', { name: 'draft' });

    const names = screen
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label') ?? button.textContent)
      .filter((name) => name !== 'Sign out');
    expect(names.sort()).toEqual([...expected].sort());
  });
});

describe('lifecycle', () => {
  it('pauses a workflow and shows its new status', async () => {
    let status: Workflow['status'] = 'ACTIVE';
    openAs('editor', {
      [LIST]: () => page([workflow({ status })]),
      [`${CREATE}/wf-1/pause`]: () => {
        status = 'PAUSED';
        return Response.json(workflow({ status }));
      },
    });

    const pause = await screen.findByRole('button', { name: 'Pause Lead intake' });
    pause.focus();
    fireEvent.click(pause);

    const resume = await screen.findByRole('button', { name: 'Resume Lead intake' });
    expect(document.activeElement).toBe(resume);
    screen.getByText('Paused');
  });

  it('refreshes the list when the status had already changed', async () => {
    let status: Workflow['status'] = 'ACTIVE';
    openAs('editor', {
      [LIST]: () => page([workflow({ status })]),
      [`${CREATE}/wf-1/pause`]: () => {
        status = 'ARCHIVED';
        return errorResponse(409, 'invalid_transition');
      },
    });

    fireEvent.click(await screen.findByRole('button', { name: 'Pause Lead intake' }));

    await screen.findByText(/status had already changed/i);
    await screen.findByText('Archived');
  });

  it('archives only after confirming', async () => {
    let status: Workflow['status'] = 'ACTIVE';
    const { calls } = openAs('owner', {
      [LIST]: () => page([workflow({ status })]),
      [`${CREATE}/wf-1/archive`]: () => {
        status = 'ARCHIVED';
        return Response.json(workflow({ status }));
      },
    });
    const posts = () => calls.mock.calls.filter(([request]) => request.method === 'POST').length;
    const open = async () => {
      fireEvent.click(await screen.findByRole('button', { name: 'Archive Lead intake' }));
      return within(screen.getByRole('dialog', { name: 'Archive Lead intake?' }));
    };

    fireEvent.click((await open()).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(posts()).toBe(0);

    fireEvent.click((await open()).getByRole('button', { name: 'Archive' }));
    await screen.findByText('Archived');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(posts()).toBe(1);
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'Lead intake' }));
  });
});

describe('creating a workflow', () => {
  const fillAndSubmit = async () => {
    fireEvent.click(await screen.findByRole('button', { name: 'New workflow' }));
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Refunds' } });
    fireEvent.click(screen.getByRole('button', { name: 'Create' }));
  };

  it('starts from an empty draft and opens it in the editor', async () => {
    const created = workflow({ id: 'wf-9', name: 'Refunds', status: 'DRAFT' });
    let body: unknown;
    const { router } = openAs('editor', {
      [LIST]: () => page([]),
      [CREATE]: async (request) => {
        body = await request.json();
        return Response.json({ workflow: created, version: version() }, { status: 201 });
      },
      [`${LIST}/wf-9`]: () =>
        Response.json({ workflow: created, latest_version: version(), published_version: null }),
    });
    await screen.findByText('No workflows yet');

    await fillAndSubmit();

    await screen.findByText('Start by adding a trigger.');
    expect(router.state.location.pathname).toBe('/w/ws-1/workflows/wf-9');
    expect(body).toEqual({
      name: 'Refunds',
      description: '',
      definition: { schema_version: '1.0', nodes: [], edges: [] },
    });
  });

  it('shows a validation problem next to its field and keeps the form', async () => {
    const details = [{ code: 'required', path: '/name', message: 'name is required' }];
    openAs('editor', {
      [LIST]: () => page([]),
      [CREATE]: () => errorResponse(422, 'validation_failed', { details }),
    });

    await fillAndSubmit();

    await screen.findByText('name is required');
    const name = screen.getByLabelText<HTMLInputElement>('Name');
    expect(name.value).toBe('Refunds');
    expect(name.getAttribute('aria-invalid')).toBe('true');
  });
});
