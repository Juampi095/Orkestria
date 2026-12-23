import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import type { components } from '../../api/schema.gen';
import { errorResponse, type Handlers } from '../../test/fakeApi';
import { openWorkspaceAs, version, workflow } from '../../test/fixtures';
import { signIn } from '../../test/renderApp';
import type { Definition } from './graph';

type Version = components['schemas']['Version'];

const PATH = '/w/ws-1/workflows/wf-1';
const GET = 'GET /api/v1/workflows/wf-1';
const SAVE = 'POST /api/v1/workflows/wf-1/versions';
const PUBLISH = 'POST /api/v1/workflows/wf-1/publish';

const triggerOnly: Definition = {
  schema_version: '1.0',
  nodes: [{ id: 'trigger_1', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } }],
  edges: [],
};

/** Keeps the saved and published versions, like the API does. */
function fakeWorkflow(definition: Definition = triggerOnly) {
  const state = {
    latest: version({ definition }),
    published: null as Version | null,
    status: 'DRAFT' as components['schemas']['Workflow']['status'],
  };
  const handlers: Handlers = {
    [GET]: () =>
      Response.json({
        workflow: workflow({ status: state.status }),
        latest_version: state.latest,
        published_version: state.published,
      }),
    [SAVE]: async (request) => {
      const body = (await request.json()) as { definition: Definition };
      const number = state.latest.version_number + 1;
      state.latest = version({ ...body, id: `v-${number}`, version_number: number });
      return Response.json(state.latest, { status: 201 });
    },
    [PUBLISH]: async (request) => {
      expect(await request.json()).toEqual({ version_id: state.latest.id });
      state.published = state.latest;
      state.status = 'ACTIVE';
      return Response.json(workflow());
    },
  };
  return { state, handlers };
}

const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>('button', { name });
const summary = (text: string | RegExp) => screen.findByText(text, { selector: '[role=status]' });
const panel = () => within(screen.getByRole('complementary', { name: 'Selected node' }));
const add = (label: string) => fireEvent.click(button(`+ ${label}`));

beforeEach(signIn);

describe('workflow editor', () => {
  it('builds a graph, saves it and publishes it', async () => {
    const { state, handlers } = fakeWorkflow({ schema_version: '1.0', nodes: [], edges: [] });
    openWorkspaceAs('editor', PATH, handlers);
    await screen.findByText('Start by adding a trigger.');
    expect(button('Save').disabled).toBe(true);

    add('Manual trigger');
    expect(button('+ Webhook trigger').disabled).toBe(true);
    add('Condition');
    add('Transform data');
    expect(panel().getByRole('heading', { name: 'Transform data' })).toBeDefined();
    fireEvent.change(panel().getByLabelText('Then go to'), { target: { value: 'condition_1' } });
    await summary('Unsaved changes · never published');
    fireEvent.click(button('Save'));

    await summary('Version 2 · never published');
    expect(state.latest.definition.nodes?.map(({ id }) => id)).toEqual([
      'trigger_1',
      'condition_1',
      'transform_1',
    ]);
    expect(state.latest.definition.edges).toEqual([
      {
        id: 'edge_1',
        source_node_id: 'transform_1',
        source_port: 'next',
        target_node_id: 'condition_1',
      },
    ]);

    fireEvent.click(button('Publish'));
    await summary('Version 2 · published');
    expect(button('Publish').disabled).toBe(true);
  });

  it('points each validation problem to its node, even after the graph changes', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      [PUBLISH]: () =>
        errorResponse(422, 'validation_failed', {
          details: [
            { code: 'unreachable_node', path: '/nodes/1', message: 'not reachable' },
            { code: 'required', path: '/nodes/2/config/url', message: 'url is required' },
            { code: 'other', path: '/nodes', message: 'about everything' },
          ],
        }),
    });
    await summary('Version 1 · never published');
    add('Transform data');
    add('HTTP request');

    fireEvent.click(button('Save and publish'));
    await screen.findByText(/fix these problems/i);
    // Se guardó aunque no se pudo publicar.
    await summary('Version 2 · never published');
    expect(state.latest.version_number).toBe(2);

    fireEvent.click(button('transform_1'));
    fireEvent.click(panel().getByRole('button', { name: 'Delete node' }));
    fireEvent.click(button('http_1'));

    expect(panel().getByRole('heading', { name: 'HTTP request' })).toBeDefined();
    expect(screen.queryByRole('button', { name: 'transform_1' })).toBeNull();
    const problem = (text: RegExp) =>
      screen.getAllByRole('listitem').find((item) => text.test(item.textContent));
    expect(problem(/url is required/)?.textContent).toContain('http_1');
    expect(problem(/not reachable/)?.textContent).not.toContain('http_1');
    screen.getByText('about everything');
  });

  it('is not dirty when the API returns the config keys in another order', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      [SAVE]: () => {
        const nodes = [
          ...(triggerOnly.nodes ?? []),
          {
            position: { y: 0, x: 260 },
            config: {},
            type: 'data.transform' as const,
            id: 'transform_1',
          },
        ];
        state.latest = version({
          id: 'v-2',
          version_number: 2,
          definition: { edges: [], nodes, schema_version: '1.0' },
        });
        return Response.json(state.latest, { status: 201 });
      },
    });
    await summary('Version 1 · never published');
    add('Transform data');
    fireEvent.click(button('Save'));

    await summary('Version 2 · never published');
  });

  it('warns about a newer version instead of replacing the edits', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Condition');

    state.latest = version({ id: 'v-2', version_number: 2, definition: triggerOnly });
    // TanStack Query vuelve a pedir los datos cuando la ventana recupera el foco.
    fireEvent(window, new Event('visibilitychange'));

    await screen.findByText(/version 2 was saved after/i);
    expect(panel().getByRole('heading', { name: 'Condition' })).toBeDefined();
    fireEvent.click(button(/discard my changes/i));
    await summary('Version 2 · never published');
  });
});

describe('unsaved changes', () => {
  it.each([
    ['another page', () => fireEvent.click(screen.getByRole('link', { name: 'Orkestria' }))],
    ['signing out', () => fireEvent.click(button('Sign out'))],
  ])('asks before %s', async (_, leave) => {
    const { handlers } = fakeWorkflow();
    const { router } = openWorkspaceAs('editor', PATH, {
      ...handlers,
      'GET /api/v1/workflows': () => Response.json({ items: [], next_cursor: null }),
    });
    await summary('Version 1 · never published');
    add('Condition');

    leave();
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(router.state.location.pathname).toBe(PATH);
    expect(panel().getByRole('heading', { name: 'Condition' })).toBeDefined();

    leave();
    fireEvent.click(await screen.findByRole('button', { name: 'Leave' }));
    await waitFor(() => expect(router.state.location.pathname).not.toBe(PATH));
  });

  it('does not ask when nothing changed', async () => {
    const { handlers } = fakeWorkflow();
    const { router } = openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');

    fireEvent.click(button('Sign out'));

    await screen.findByLabelText('Email');
    expect(router.state.location.pathname).toBe('/login');
  });
});

describe('access', () => {
  it.each([
    ['a viewer', 'viewer' as const, 'ACTIVE' as const],
    ['an archived workflow', 'owner' as const, 'ARCHIVED' as const],
  ])('is read-only for %s', async (_, role, status) => {
    const { state, handlers } = fakeWorkflow();
    state.status = status;
    openWorkspaceAs(role, PATH, handlers);
    await summary('Version 1 · never published');

    expect(screen.queryByRole('group', { name: 'Add a node' })).toBeNull();
    expect(screen.queryByRole('button', { name: /save|publish/i })).toBeNull();
  });

  it('explains that a workflow does not exist', async () => {
    openWorkspaceAs('viewer', PATH, { [GET]: () => errorResponse(404, 'workflow_not_found') });
    await screen.findByRole('heading', { name: 'Workflow not found' });
  });
});
