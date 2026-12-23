import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { errorResponse, type Handlers } from '../../test/fakeApi';
import { openWorkspaceAs, version, workflow } from '../../test/fixtures';
import { signIn } from '../../test/renderApp';
import type { Workflow } from '../workflows/queries';
import type { Role } from '../workspaces/useWorkspace';
import { describeEvent } from './describeEvent';
import type { Execution, ExecutionEvent, NodeExecution } from './queries';

const LIST = 'GET /api/v1/executions';
const DETAIL = 'GET /api/v1/executions/ex-1';
const NODES = 'GET /api/v1/executions/ex-1/nodes';
const EVENTS = 'GET /api/v1/executions/ex-1/events';
const CANCEL = 'POST /api/v1/executions/ex-1/cancel';
const START = 'POST /api/v1/workflows/wf-1/executions';
const WORKFLOW = 'GET /api/v1/workflows/wf-1';

const HISTORY_PATH = '/w/ws-1/workflows/wf-1/executions';
const EXECUTION_PATH = '/w/ws-1/executions/ex-1';

function execution(overrides: Partial<Execution> = {}): Execution {
  return {
    id: 'ex-1',
    workspace_id: 'ws-1',
    workflow_id: 'wf-1',
    workflow_version_id: 'v-1',
    trigger_type: 'manual',
    status: 'SUCCEEDED',
    created_at: '2026-12-23T10:00:00Z',
    started_at: '2026-12-23T10:00:01Z',
    finished_at: '2026-12-23T10:00:03Z',
    cancel_requested_at: null,
    idempotency_key: null,
    trigger_payload: { name: 'Ana' },
    final_output: { greeting: 'Hi Ana' },
    ...overrides,
  };
}

const running = (overrides: Partial<Execution> = {}) =>
  execution({ status: 'RUNNING', finished_at: null, final_output: null, ...overrides });

function node(overrides: Partial<NodeExecution> = {}): NodeExecution {
  return {
    id: 'ne-1',
    node_id: 'http_1',
    node_type: 'action.http',
    status: 'SUCCEEDED',
    attempt_count: 1,
    input: {},
    output: { status_code: 200 },
    error: null,
    created_at: '2026-12-23T10:00:01Z',
    started_at: '2026-12-23T10:00:01Z',
    finished_at: '2026-12-23T10:00:02Z',
    ...overrides,
  };
}

const items = (list: unknown[], nextCursor: string | null = null) =>
  Response.json({ items: list, next_cursor: nextCursor });

function workflowHandler(
  trigger: 'trigger.manual' | 'trigger.webhook' = 'trigger.manual',
  status: Workflow['status'] = 'ACTIVE',
): Handlers {
  const published = version({
    version_number: 3,
    definition: {
      schema_version: '1.0',
      nodes: [{ id: 'trigger_1', type: trigger, config: {}, position: { x: 0, y: 0 } }],
      edges: [],
    },
  });
  return {
    [WORKFLOW]: () =>
      Response.json({
        workflow: workflow({ status }),
        latest_version: published,
        published_version: published,
      }),
  };
}

/** The three reads of the execution page, answered with whatever `state` holds. */
function fakeExecution(initial: Execution, nodes: NodeExecution[] = [node()]) {
  const state = { execution: initial, nodes, events: [] as ExecutionEvent[] };
  const handlers: Handlers = {
    ...workflowHandler(),
    [DETAIL]: () => Response.json(state.execution),
    [NODES]: () => items(state.nodes),
    [EVENTS]: () => items(state.events),
  };
  return { state, handlers };
}

const open = (role: Role, path: string, handlers: Handlers) =>
  openWorkspaceAs(role, path, handlers);
const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name });
const status = (text: string) => screen.findByText(text, { selector: '[role=status] *' });
const countCalls = (calls: ReturnType<typeof open>['calls'], path: string) =>
  calls.mock.calls.filter(([request]) => new URL(request.url).pathname === path).length;

beforeEach(signIn);

describe('running a workflow', () => {
  it('sends the payload without losing digits and opens the execution', async () => {
    const { handlers } = fakeExecution(execution());
    let body = '';
    const { router } = open('editor', HISTORY_PATH, {
      ...handlers,
      [LIST]: () => items([]),
      [START]: async (request) => {
        body = await request.text();
        return Response.json({ execution_id: 'ex-1' }, { status: 202 });
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Run' }));
    expect(screen.getByText('Runs version 3, the published one.')).toBeDefined();
    const dialog = within(screen.getByRole('dialog'));
    const payload = dialog.getByLabelText('Payload (JSON)');

    fireEvent.change(payload, { target: { value: '{"id": ' } });
    fireEvent.click(dialog.getByRole('button', { name: 'Run' }));
    expect(payload.getAttribute('aria-invalid')).toBe('true');
    expect(body).toBe('');

    fireEvent.change(payload, { target: { value: '{"id": 12345678901234567891}' } });
    fireEvent.click(dialog.getByRole('button', { name: 'Run' }));

    await status('Succeeded');
    expect(body).toBe('{"payload":{"id":12345678901234567891}}');
    expect(router.state.location.pathname).toBe(EXECUTION_PATH);
  });

  it.each([
    [() => errorResponse(409, 'workflow_not_active'), 'This workflow is no longer active.'],
    [() => errorResponse(413, 'body_too_large'), /the limit is 256 KiB/],
    [() => Promise.reject(new TypeError('offline')), /It may have started anyway/],
  ])('explains why it could not start (%#)', async (respond, message) => {
    open('owner', HISTORY_PATH, {
      ...workflowHandler(),
      [LIST]: () => items([]),
      [START]: respond,
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Run' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Run' }));

    await screen.findByText(message);
  });

  it('keeps the reason on screen when the workflow can no longer run', async () => {
    let state: Workflow['status'] = 'ACTIVE';
    const { calls } = open('owner', HISTORY_PATH, {
      [WORKFLOW]: (request) => workflowHandler('trigger.manual', state)[WORKFLOW]!(request),
      [LIST]: () => items([]),
      [START]: () => {
        state = 'PAUSED';
        return errorResponse(409, 'workflow_not_active');
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Run' }));
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.click(dialog.getByRole('button', { name: 'Run' }));

    await screen.findByText('Paused');
    expect(countCalls(calls, '/api/v1/workflows/wf-1')).toBe(2);
    expect(dialog.getByText('This workflow is no longer active.')).toBeDefined();

    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('button', { name: 'Run' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('main'));
  });

  it('starts only once, and stays open until it knows the result', async () => {
    const { handlers } = fakeExecution(execution());
    let respond: (response: Response) => void = () => {};
    const { calls, router } = open('owner', HISTORY_PATH, {
      ...handlers,
      [LIST]: () => items([]),
      [START]: () => new Promise((resolve) => (respond = resolve)),
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Run' }));
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.click(dialog.getByRole('button', { name: 'Run' }));

    fireEvent.click(await dialog.findByRole('button', { name: 'Starting…' }));
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    expect(screen.getByRole('dialog')).toBeDefined();
    respond(Response.json({ execution_id: 'ex-1' }, { status: 202 }));

    await status('Succeeded');
    expect(router.state.location.pathname).toBe(EXECUTION_PATH);
    expect(countCalls(calls, '/api/v1/workflows/wf-1/executions')).toBe(1);
  });

  it.each([
    ['viewer', 'trigger.manual', 'ACTIVE'],
    ['owner', 'trigger.webhook', 'ACTIVE'],
    ['owner', 'trigger.manual', 'PAUSED'],
  ] as const)('is not offered to a %s with %s and status %s', async (role, trigger, state) => {
    open(role, HISTORY_PATH, { ...workflowHandler(trigger, state), [LIST]: () => items([]) });
    await screen.findByText('No executions yet');
    expect(screen.queryByRole('button', { name: 'Run' })).toBeNull();
  });
});

describe('execution history', () => {
  it('filters by status, keeps the filter in the URL and pages', async () => {
    const { router } = open('viewer', HISTORY_PATH, {
      ...workflowHandler(),
      [LIST]: (request) => {
        const query = new URL(request.url).searchParams;
        expect(query.get('workflow_id')).toBe('wf-1');
        if (query.get('status') !== 'FAILED') return items([execution()]);
        return query.get('cursor') === 'next'
          ? items([execution({ id: 'ex-3', status: 'FAILED' })])
          : items([execution({ id: 'ex-2', status: 'FAILED' })], 'next');
      },
    });
    await screen.findByText('Manual · took 2.0 s');

    fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'FAILED' } });
    fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));

    await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(2));
    expect(screen.getAllByText('Failed', { selector: 'span' })).toHaveLength(2);
    expect(router.state.location.search).toBe('?status=FAILED');
  });

  it('polls only while something is unfinished', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let current = running();
    const { calls } = open('viewer', HISTORY_PATH, {
      ...workflowHandler(),
      [LIST]: () => items([current]),
    });
    await screen.findByText('Running', { selector: 'span' });

    current = execution();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    await screen.findByText('Succeeded', { selector: 'span' });

    const before = countCalls(calls, '/api/v1/executions');
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(countCalls(calls, '/api/v1/executions')).toBe(before);
  });
});

describe('execution history without polling', () => {
  it('shows new executions on refresh', async () => {
    let list = [execution()];
    open('viewer', HISTORY_PATH, { ...workflowHandler(), [LIST]: () => items(list) });
    await screen.findByText('Succeeded', { selector: 'span' });

    list = [execution({ id: 'ex-2', status: 'FAILED' }), ...list];
    fireEvent.click(button('Refresh'));

    await screen.findByText('Failed', { selector: 'span' });
  });

  it('keeps the keyboard focus on the page when retrying', async () => {
    let respond = () => errorResponse(403, 'forbidden');
    open('viewer', HISTORY_PATH, { ...workflowHandler(), [LIST]: () => respond() });
    const retry = await screen.findByRole('button', { name: 'Try again' });

    respond = () => items([]);
    retry.focus();
    fireEvent.click(retry);

    await screen.findByText('No executions yet');
    expect(document.activeElement).toBe(screen.getByRole('main'));
  });
});

describe('execution page', () => {
  it('polls until it finishes, and its last read has the final nodes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { state, handlers } = fakeExecution(running(), [
      node({ status: 'RUNNING', output: null, finished_at: null }),
    ]);
    const { calls } = open('viewer', EXECUTION_PATH, {
      ...handlers,
      // Termina justo después de leer la ejecución: los nodos se leen con ella ya terminada.
      [DETAIL]: async () => {
        const response = Response.json(state.execution);
        await Promise.resolve();
        if (state.execution.status === 'SUCCEEDED') state.nodes = [node()];
        return response;
      },
    });
    await status('Running');

    state.execution = execution();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    await status('Succeeded');
    expect(
      within(screen.getByRole('region', { name: 'Nodes' })).getByText('Succeeded'),
    ).toBeDefined();

    const before = countCalls(calls, '/api/v1/executions/ex-1');
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(countCalls(calls, '/api/v1/executions/ex-1')).toBe(before);
  });

  it('keeps every digit of the values after a refresh', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { state, handlers } = fakeExecution(running());
    open('viewer', EXECUTION_PATH, {
      ...handlers,
      // A mano: JSON.stringify redondearía el número.
      [DETAIL]: () =>
        new Response(JSON.stringify(state.execution).replace('"Ana"', '12345678901234567891')),
    });
    await status('Running');
    fireEvent.click(screen.getAllByText('Input')[0]!);
    await screen.findByText(/"name": 12345678901234567891/);

    state.execution = execution();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    await status('Succeeded');
    screen.getByText(/"name": 12345678901234567891/);
  });

  it('keeps what it shows, and keeps trying, when a refresh fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { state, handlers } = fakeExecution(running());
    let failing = false;
    open('viewer', EXECUTION_PATH, {
      ...handlers,
      [DETAIL]: () =>
        failing ? errorResponse(400, 'bad_request') : Response.json(state.execution),
    });
    await status('Running');

    failing = true;
    await act(() => vi.advanceTimersByTimeAsync(2000));
    await screen.findByText(/Could not refresh this page/);
    await status('Running');

    failing = false;
    state.execution = execution();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    await status('Succeeded');
    expect(screen.queryByText(/Could not refresh this page/)).toBeNull();
  });

  it('shows why a node failed and its values, with every digit', async () => {
    const failed = node({
      status: 'FAILED',
      attempt_count: 3,
      output: null,
      error: {
        kind: 'retryable',
        code: 'http_status',
        message: 'the server answered 503',
        details: { status_code: 503, body_excerpt: 'down for maintenance' },
      },
    });
    open('viewer', EXECUTION_PATH, {
      ...fakeExecution(execution({ status: 'FAILED', final_output: null })).handlers,
      // A mano: JSON.stringify redondearía el número.
      [NODES]: () =>
        new Response(
          JSON.stringify({ items: [failed] }).replace(
            '"input":{}',
            '"input":{"id":12345678901234567891}',
          ),
        ),
    });
    const nodes = within(await screen.findByRole('region', { name: 'Nodes' }));

    expect(nodes.getByText(/the server answered 503/).textContent).toContain('(http_status)');
    expect(nodes.getByText('3 attempts · 1.0 s')).toBeDefined();
    expect(nodes.queryByText('Output')).toBeNull();
    fireEvent.click(nodes.getByText('Input'));
    await nodes.findByText(/12345678901234567891/);
    fireEvent.click(nodes.getByText('Start of the response'));
    await nodes.findByText(/down for maintenance/);
  });

  it('cancels, and stops offering it', async () => {
    const { state, handlers } = fakeExecution(running());
    open('editor', EXECUTION_PATH, {
      ...handlers,
      [CANCEL]: () => {
        state.execution = running({ status: 'CANCEL_REQUESTED' });
        return Response.json(state.execution);
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel execution' }));

    await status('Cancelling');
    expect(screen.queryByRole('button', { name: 'Cancel execution' })).toBeNull();
    expect(document.activeElement?.textContent).toBe('Cancelling');
  });

  it('shows the result if it finished before the cancellation', async () => {
    const { state, handlers } = fakeExecution(running());
    open('editor', EXECUTION_PATH, {
      ...handlers,
      [CANCEL]: () => {
        state.execution = execution();
        return errorResponse(409, 'execution_finished');
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel execution' }));

    await screen.findByText('It had already finished.');
    await status('Succeeded');
  });

  it('does not offer to cancel to a viewer', async () => {
    open('viewer', EXECUTION_PATH, fakeExecution(running()).handlers);
    await status('Running');
    expect(screen.queryByRole('button', { name: 'Cancel execution' })).toBeNull();
  });

  it('says when it does not exist', async () => {
    open('viewer', EXECUTION_PATH, { [DETAIL]: () => errorResponse(404, 'execution_not_found') });
    await screen.findByRole('heading', { name: 'Execution not found' });
  });
});

describe('timeline', () => {
  it.each([
    ['execution.queued', { trigger_type: 'webhook' }, 'Queued by the webhook'],
    ['node.started', { node_id: 'http_1', attempt: 1 }, 'http_1 started'],
    ['node.started', { node_id: 'http_1', attempt: 2 }, 'http_1 started (attempt 2)'],
    ['node.failed', { node_id: 'http_1', error_code: 'timeout' }, 'http_1 failed with timeout'],
    ['node.paused', { node_id: 'http_1' }, 'http_1: node.paused'],
    ['execution.archived', {}, 'execution.archived'],
  ])('describes %s', (type, payload, expected) => {
    expect(describeEvent({ type, payload: payload as ExecutionEvent['payload'] })).toBe(expected);
  });
});

describe('from the editor', () => {
  it('runs only once the changes are published', async () => {
    open('editor', '/w/ws-1/workflows/wf-1', workflowHandler());
    await screen.findByText('Version 3 · published');
    expect(button('Run').disabled).toBe(false);

    fireEvent.click(button('+ Transform data'));
    expect(button('Run').disabled).toBe(true);
  });
});
