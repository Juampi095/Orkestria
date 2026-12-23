import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import type { components } from '../../api/schema.gen';
import { endSession } from '../../api/session';
import { parseJson } from '../../lib/json';
import { errorResponse, type Handlers } from '../../test/fakeApi';
import { openWorkspaceAs, version, workflow } from '../../test/fixtures';
import { inMinutes, signIn } from '../../test/renderApp';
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
      const body = parseJson(await request.text()) as { definition: Definition };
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
const isAvailable = (name: string) => button(name).getAttribute('aria-disabled') === 'false';
const summary = (text: string | RegExp) => screen.findByText(text, { selector: '[role=status]' });
const graphRegion = () => screen.getByRole('group', { name: 'Workflow graph' });
const panel = () => within(screen.getByRole('complementary', { name: 'Selected node' }));
const add = (label: string) => fireEvent.click(button(`+ ${label}`));

/** Adds a node that runs right after the trigger, and leaves it selected. */
async function connectTriggerTo(label: string, id: string) {
  add(label);
  // Los nodos no son visibles en jsdom (nunca se miden), pero reciben el clic.
  fireEvent.click(screen.getByText('trigger_1'));
  fireEvent.change(await panel().findByLabelText('Then go to'), { target: { value: id } });
  fireEvent.click(screen.getByText(id));
  await panel().findByRole('heading', { name: label });
}

beforeEach(signIn);

describe('workflow editor', () => {
  it('builds a graph, saves it and publishes it', async () => {
    const { state, handlers } = fakeWorkflow({ schema_version: '1.0', nodes: [], edges: [] });
    openWorkspaceAs('editor', PATH, handlers);
    await screen.findByText('Start by adding a trigger.');
    expect(isAvailable('Save')).toBe(false);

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
    expect(isAvailable('Publish')).toBe(false);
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
            config: { fields: {} },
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

describe('node configuration', () => {
  const group = (name: string, within_ = panel()) => within(within_.getByRole('group', { name }));
  const set = (element: HTMLElement, value: string) =>
    fireEvent.change(element, { target: { value } });
  const savedConfig = async (state: { latest: Version }, id: string) => {
    fireEvent.click(button('Save'));
    await screen.findByText(/^Version 2/);
    return state.latest.definition.nodes?.find((node) => node.id === id)?.config;
  };

  it('compares the output of a previous node with a number', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Condition');
    // Sin conectar, ningún nodo corre antes: no hay de dónde leer.
    group('If').getByText(/connect it first/i);

    fireEvent.click(panel().getByRole('button', { name: 'Delete node' }));
    await connectTriggerTo('Condition', 'condition_1');
    set(group('If').getByLabelText('Node'), 'trigger_1');
    set(group('If').getByLabelText('Path in its output'), '/payload/total');
    set(panel().getByLabelText('Comparison'), 'greater_than');
    set(group('Compared to').getByLabelText('Type'), 'number');
    set(group('Compared to').getByLabelText('Value'), '1e');
    group('Compared to').getByText(/enter a number/i);
    set(group('Compared to').getByLabelText('Value'), '100');

    expect(await savedConfig(state, 'condition_1')).toEqual({
      left: { kind: 'reference', node_id: 'trigger_1', path: '/payload/total' },
      operator: 'greater_than',
      right: { kind: 'literal', value: 100 },
    });
  });

  it('builds fields with operations and does not let a name overwrite another', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Transform data');
    const rename = (position: number, name: string) => {
      const input = panel().getByLabelText(`Name of field ${position}`);
      set(input, name);
      fireEvent.blur(input);
    };

    fireEvent.click(panel().getByRole('button', { name: 'Add a field' }));
    rename(1, 'email');
    set(group('Value of email').getByLabelText('Value'), 'ANA@EXAMPLE.COM');
    set(group('Value of email').getByLabelText('Source'), 'operation');
    fireEvent.click(panel().getByRole('button', { name: 'Add a field' }));
    rename(2, 'email');
    panel().getByText(/email is already in use/);
    set(group('Value of field_2').getByLabelText('Value'), 'kept');

    expect(await savedConfig(state, 'transform_1')).toEqual({
      fields: {
        email: {
          kind: 'operation',
          name: 'lowercase',
          args: [{ kind: 'literal', value: 'ANA@EXAMPLE.COM' }],
        },
        field_2: { kind: 'literal', value: 'kept' },
      },
    });
  });

  it('configures an HTTP request without sending what was left by default', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('HTTP request');
    const body = () => panel().getByLabelText<HTMLInputElement>('Send a JSON body');
    expect(body().disabled).toBe(true);

    set(panel().getByLabelText('Method'), 'POST');
    set(panel().getByLabelText('URL'), 'https://api.example.com');
    panel().getByText(/failed POST is not retried/);
    fireEvent.click(body());
    set(group('Body').getByLabelText('Type'), 'json');
    set(group('Body').getByLabelText('Value'), '{"id": 12345678901234567890}');
    set(panel().getByLabelText(/^Timeout/), '500');
    set(panel().getByLabelText(/^Timeout/), '');

    const config = await savedConfig(state, 'http_1');
    expect(config).toMatchObject({ method: 'POST', url: 'https://api.example.com' });
    expect(Object.keys(config ?? {}).sort()).toEqual(['body', 'method', 'url']);
    expect(JSON.stringify(config?.body)).toContain('{"id":12345678901234567890}');
  });

  it('does not change numbers a double cannot hold', async () => {
    const { handlers } = fakeWorkflow();
    const id = '12345678901234567890';
    const nodes = `[{"id":"trigger_1","type":"trigger.manual"},{"id":"n","type":"data.transform",
      "config":{"fields":{"id":{"kind":"literal","value":${id}}}},"position":{"x":300,"y":0}}]`;
    const detail = JSON.stringify({
      workflow: workflow(),
      latest_version: version(),
      published_version: null,
    }).replace('"nodes":[]', `"nodes":${nodes}`);
    let sent = '';
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      [GET]: () => new Response(detail),
      [SAVE]: async (request) => {
        sent = await request.text();
        return errorResponse(409, 'workflow_archived');
      },
    });
    await summary('Version 1 · never published');
    add('Condition');
    fireEvent.click(button('Save'));

    await screen.findByText(/was archived/);
    expect(sent).toContain(`"value":${id}}`);
  });

  it('shows a configuration it does not understand instead of dropping part of it', async () => {
    const { handlers } = fakeWorkflow({
      schema_version: '1.0',
      nodes: [
        ...(triggerOnly.nodes ?? []),
        { id: 'h', type: 'action.http', config: { method: 'GET', url: 'u', connection_id: 'c' } },
      ],
    });
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      [SAVE]: () => {
        const details = [{ code: 'x', path: '/definition/nodes/1/config/url', message: 'bad url' }];
        return errorResponse(422, 'validation_failed', { details });
      },
    });
    await summary('Version 1 · never published');
    add('Condition');
    fireEvent.click(button('Save'));
    fireEvent.click(await screen.findByRole('button', { name: 'h' }));

    panel().getByText('This configuration cannot be edited here.');
    panel().getByText(/connection_id/);
    screen.getByText('url:');
  });
});

describe('recovering unsaved changes', () => {
  const setup = async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      'GET /api/v1/workflows': () => Response.json({ items: [], next_cursor: null }),
      'POST /api/v1/auth/login': () =>
        Response.json({ access_token: 't2', token_type: 'Bearer', expires_at: inMinutes(30) }),
    });
    await summary('Version 1 · never published');
    add('Condition');
    await summary('Unsaved changes · never published');
    return state;
  };
  const login = async () => {
    set(await screen.findByLabelText('Email'), 'ana@example.com');
    set(screen.getByLabelText('Password'), 'x');
    fireEvent.click(button('Sign in'));
  };
  const set = (element: HTMLElement, value: string) =>
    fireEvent.change(element, { target: { value } });

  it('brings them back after the session expires, until they are saved', async () => {
    const state = await setup();
    act(() => endSession('expired'));
    await login();

    await screen.findByText('Your unsaved changes were recovered.');
    fireEvent.click(button('Save'));
    await summary('Version 2 · never published');
    expect(state.latest.definition.nodes).toHaveLength(2);

    add('Transform data');
    await summary('Unsaved changes · never published');
    expect(screen.queryByText('Your unsaved changes were recovered.')).toBeNull();
  });

  it('can discard them, and warns if there is a newer version', async () => {
    const state = await setup();
    act(() => endSession('expired'));
    state.latest = version({ id: 'v-2', version_number: 2, definition: triggerOnly });
    await login();

    await screen.findByText(/version 2 was saved after/i);
    fireEvent.click(button('Discard them'));

    await summary('Version 2 · never published');
    expect(Object.keys(sessionStorage).filter((key) => key.includes('draft'))).toEqual([]);
  });

  it.each([
    [
      'leaving without saving',
      async () => {
        fireEvent.click(screen.getByRole('link', { name: 'Orkestria' }));
        fireEvent.click(await screen.findByRole('button', { name: 'Leave' }));
        await screen.findByText('No workflows yet');
      },
    ],
    [
      'signing out',
      async () => {
        fireEvent.click(button('Sign out'));
        fireEvent.click(await screen.findByRole('button', { name: 'Leave' }));
        await screen.findByLabelText('Email');
      },
    ],
  ])('forgets them after %s', async (_, leave) => {
    await setup();
    expect(Object.keys(sessionStorage).some((key) => key.includes('draft'))).toBe(true);
    await leave();
    expect(Object.keys(sessionStorage).some((key) => key.includes('draft'))).toBe(false);
  });

  it('does not show them to another user', async () => {
    const { handlers } = fakeWorkflow();
    const draft = { userId: 'someone-else', base: version(), definition: triggerOnly };
    sessionStorage.setItem('orkestria.draft.wf-1', JSON.stringify(draft));
    openWorkspaceAs('editor', PATH, {
      ...handlers,
      [GET]: () =>
        Response.json({
          workflow: workflow(),
          latest_version: version(),
          published_version: null,
        }),
    });
    await summary('Version 1 · never published');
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

describe('regressions', () => {
  const LIST = 'GET /api/v1/workflows';
  const emptyList = () => Response.json({ items: [], next_cursor: null });
  const set = (element: HTMLElement, value: string) =>
    fireEvent.change(element, { target: { value } });
  const goToDashboard = async () => {
    fireEvent.click(screen.getByRole('link', { name: 'Orkestria' }));
    await screen.findByText('No workflows yet');
  };
  const refetchOnFocus = () => fireEvent(window, new Event('visibilitychange'));

  it('keeps a big number exact after saving, leaving and saving again', async () => {
    const big = (digits: string): Definition => ({
      ...triggerOnly,
      nodes: [
        ...(triggerOnly.nodes ?? []),
        {
          id: 'n',
          type: 'data.transform',
          config: { fields: { a: { kind: 'literal', value: parseJson(digits) } } },
          position: { x: 300, y: 0 },
        },
      ],
    });
    const { state, handlers } = fakeWorkflow(big('12345678901234567890'));
    const { router } = openWorkspaceAs('editor', PATH, { ...handlers, [LIST]: emptyList });
    await summary('Version 1 · never published');
    fireEvent.click(screen.getByText('n'));
    set(await panel().findByLabelText('Value'), '99999999999999999999');
    fireEvent.click(button('Save'));
    await summary('Version 2 · never published');
    await waitFor(() => expect(isAvailable('Publish')).toBe(true));

    await goToDashboard();
    await act(() => router.navigate(PATH));
    await summary('Version 2 · never published');
    add('Condition');
    fireEvent.click(button('Save'));
    await summary('Version 3 · never published');

    expect(JSON.stringify(state.latest)).toContain('"value":99999999999999999999');
  });

  it('does not publish over a version it had not seen', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Condition');
    state.latest = version({ id: 'v-2', version_number: 2 });

    fireEvent.click(button('Save and publish'));

    await screen.findByText(/version 2 was saved while you were editing/i);
    await summary('Version 3 · never published');
    expect(state.published).toBeNull();
    fireEvent.click(button('Publish'));
    await summary('Version 3 · published');
  });

  it('deletes with the keyboard only from the canvas', async () => {
    const { handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Transform data');
    const addField = panel().getByRole('button', { name: 'Add a field' });

    fireEvent.keyDown(addField, { key: 'Backspace', code: 'Backspace' });
    fireEvent.keyUp(addField, { key: 'Backspace', code: 'Backspace' });
    // React Flow borra de forma asíncrona: hay que darle tiempo a equivocarse.
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
    expect(panel().getByRole('heading', { name: 'Transform data' })).toBeDefined();

    const node = screen.getByText('transform_1', { selector: 'span' });
    fireEvent.keyDown(node, { key: 'Backspace', code: 'Backspace' });
    await waitFor(() => expect(panel().queryByRole('heading')).toBeNull());
    expect(document.activeElement).toBe(graphRegion());
  });

  it('opens the version just saved when coming back before the refresh ends', async () => {
    const { handlers } = fakeWorkflow();
    let saved = false;
    const { router } = openWorkspaceAs('editor', PATH, {
      ...handlers,
      [LIST]: emptyList,
      [SAVE]: async (request) => {
        const response = await handlers[SAVE]?.(request);
        saved = true;
        return response ?? Response.error();
      },
      [GET]: (request) =>
        // Tras guardar, el refresco no llega nunca.
        saved ? new Promise<Response>(() => {}) : (handlers[GET]?.(request) ?? Response.error()),
    });
    await summary('Version 1 · never published');
    add('Condition');
    fireEvent.click(button('Save'));
    await summary('Version 2 · never published');

    await goToDashboard();
    await act(() => router.navigate(PATH));

    await summary('Version 2 · never published');
    screen.getByText('condition_1');
  });

  it('keeps the unsaved changes and says why when the workflow becomes read-only', async () => {
    const { state, handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Condition');

    state.status = 'ARCHIVED';
    refetchOnFocus();

    await screen.findByText(/can no longer be saved/i);
    expect(sessionStorage.getItem('orkestria.draft.wf-1')).toContain('condition_1');
  });

  it('keeps what is being typed in a field when another one is removed', async () => {
    const { handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Transform data');
    const field = (name: string) =>
      within(panel().getByRole('group', { name: `Value of ${name}` }));
    fireEvent.click(panel().getByRole('button', { name: 'Add a field' }));
    fireEvent.click(panel().getByRole('button', { name: 'Add a field' }));
    set(field('field_1').getByLabelText('Type'), 'number');
    set(field('field_1').getByLabelText('Value'), '1e');
    set(field('field_2').getByLabelText('Type'), 'json');
    set(field('field_2').getByLabelText('Value'), '{"a":');

    fireEvent.click(panel().getByRole('button', { name: 'Remove field field_1' }));

    expect(field('field_2').getByLabelText<HTMLInputElement>('Value').value).toBe('{"a":');
  });

  it('keeps the keyboard focus when what had it goes away', async () => {
    const { handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Transform data');
    const press = (target: HTMLElement) => {
      target.focus();
      fireEvent.click(target);
    };

    const addField = panel().getByRole('button', { name: 'Add a field' });
    press(addField);
    press(panel().getByRole('button', { name: 'Remove field field_1' }));
    expect(document.activeElement).toBe(addField);

    press(panel().getByRole('button', { name: 'Delete node' }));
    expect(document.activeElement).toBe(graphRegion());
  });

  it('leaves the focus on a node when there is nothing selected to delete', async () => {
    const { handlers } = fakeWorkflow();
    openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    const node = screen.getByText('trigger_1').closest<HTMLElement>('.react-flow__node')!;

    node.focus();
    fireEvent.keyDown(node, { key: 'Backspace', code: 'Backspace' });

    expect(document.activeElement).toBe(node);
  });

  it('does not save twice while the first save is on its way', async () => {
    const { handlers } = fakeWorkflow();
    const { calls } = openWorkspaceAs('editor', PATH, handlers);
    await summary('Version 1 · never published');
    add('Transform data');

    fireEvent.click(button('Save'));
    await waitFor(() => expect(isAvailable('Save')).toBe(false));
    fireEvent.click(button('Save'));

    await summary('Version 2 · never published');
    const saves = calls.mock.calls.filter(([request]) => request.method === 'POST');
    expect(saves).toHaveLength(1);
  });
});
