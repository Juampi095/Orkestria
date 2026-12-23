import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { errorResponse, type Handlers } from '../../test/fakeApi';
import { openWorkspaceAs, version, workflow } from '../../test/fixtures';
import { signIn } from '../../test/renderApp';
import type { Workflow } from '../workflows/queries';
import type { Role } from '../workspaces/useWorkspace';

const GET = 'GET /api/v1/workflows/wf-1/webhook';
const ROTATE = 'POST /api/v1/workflows/wf-1/webhook';

const webhook = {
  workflow_id: 'wf-1',
  public_id: 'abc',
  path: '/api/v1/hooks/abc',
  enabled: true,
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-02T10:00:00Z',
};

async function openTrigger(role: Role, handlers: Handlers, status: Workflow['status'] = 'DRAFT') {
  const latest = version({
    definition: {
      schema_version: '1.0',
      nodes: [{ id: 'trigger_1', type: 'trigger.webhook', config: {}, position: { x: 0, y: 0 } }],
      edges: [],
    },
  });
  const { calls } = openWorkspaceAs(role, '/w/ws-1/workflows/wf-1', {
    'GET /api/v1/workflows/wf-1': () =>
      Response.json({
        workflow: workflow({ status }),
        latest_version: latest,
        published_version: null,
      }),
    ...handlers,
  });
  fireEvent.click(await screen.findByText('trigger_1'));
  return calls;
}

const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const url = () => screen.findByLabelText<HTMLInputElement>('Webhook URL');

beforeEach(signIn);

describe('webhook settings', () => {
  it('creates the webhook and shows its secret only until the dialog is closed', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    let created = false;
    await openTrigger('editor', {
      [GET]: () => (created ? Response.json(webhook) : errorResponse(404, 'webhook_not_found')),
      [ROTATE]: () => {
        created = true;
        return Response.json({ ...webhook, secret: 's3cret' });
      },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Create webhook' }));

    const dialog = within(await screen.findByRole('dialog'));
    fireEvent.click(dialog.getByRole('button', { name: 'Copy secret' }));
    await dialog.findByText('Copied.');
    expect(writeText).toHaveBeenCalledWith('s3cret');
    fireEvent.click(dialog.getByRole('button', { name: 'I copied it' }));

    await waitFor(() => expect(screen.queryByDisplayValue('s3cret')).toBeNull());
    expect((await url()).value).toBe(`${window.location.origin}/api/v1/hooks/abc`);
  });

  it('blocks the page while it is created, so the secret cannot be missed', async () => {
    let respond: (response: Response) => void = () => {};
    await openTrigger('editor', {
      [GET]: () => errorResponse(404, 'webhook_not_found'),
      [ROTATE]: () => new Promise((resolve) => (respond = resolve)),
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Create webhook' }));

    const waiting = await screen.findByRole('dialog', { name: 'Creating the webhook' });
    fireEvent(waiting, new Event('cancel', { cancelable: true }));
    expect(screen.getByRole('dialog', { name: 'Creating the webhook' })).toBeDefined();

    respond(Response.json({ ...webhook, secret: 's3cret' }));
    await screen.findByDisplayValue('s3cret');
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
  });

  it('asks before replacing the secret', async () => {
    const calls = await openTrigger('owner', {
      [GET]: () => Response.json(webhook),
      [ROTATE]: () => Response.json({ ...webhook, secret: 'new' }),
    });
    await url();
    const rotations = () => calls.mock.calls.filter(([{ method }]) => method === 'POST').length;

    click('Replace secret');
    const confirmation = within(screen.getByRole('dialog', { name: 'Replace the secret?' }));
    expect(rotations()).toBe(0);
    fireEvent.click(confirmation.getByRole('button', { name: 'Replace secret' }));

    await screen.findByDisplayValue('new');
    expect(rotations()).toBe(1);
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
  });

  it('leaves the value selected when it cannot copy', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: undefined });
    await openTrigger('owner', { [GET]: () => Response.json(webhook) });
    const input = await url();
    click('Copy webhook url');

    await screen.findByText(/Could not copy it/);
    expect(input.selectionEnd).toBe(input.value.length);
    expect(input.selectionStart).toBe(0);
  });

  it('does not ask for it as a viewer, who may not read it', async () => {
    const calls = await openTrigger('viewer', {});
    await screen.findByText(/Only owners and editors/);
    expect(calls.mock.calls.some(([request]) => request.url.endsWith('/webhook'))).toBe(false);
  });

  it('does not offer changes in an archived workflow', async () => {
    await openTrigger('owner', { [GET]: () => Response.json(webhook) }, 'ARCHIVED');
    await url();
    expect(screen.queryByRole('button', { name: 'Replace secret' })).toBeNull();
  });

  it('shows a failed load instead of offering to create it', async () => {
    await openTrigger('owner', { [GET]: () => errorResponse(403, 'forbidden') });
    await screen.findByText('Could not load the webhook.');
    expect(screen.queryByRole('button', { name: 'Create webhook' })).toBeNull();
  });
});
