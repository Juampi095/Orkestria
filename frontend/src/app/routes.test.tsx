import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { endSession, getSession, startSession } from '../api/session';
import { errorResponse, stubApi as stubHandlers } from '../test/fakeApi';
import { version, workflow } from '../test/fixtures';
import { inMinutes, renderApp, signIn } from '../test/renderApp';

const LOGIN = 'POST /api/v1/auth/login';
const ME = 'GET /api/v1/auth/me';
const RENEW = 'POST /api/v1/auth/token/renew';

const MINUTE = 60_000;

const token = (accessToken: string) =>
  Response.json({ access_token: accessToken, token_type: 'Bearer', expires_at: inMinutes(30) });

const me = (workspaces = [{ id: 'ws-1', name: 'Acme', role: 'owner' }]) =>
  Response.json({ user: { id: 'u-1', email: 'ana@example.com' }, workspaces });

// La página de inicio pide los workflows; estos tests no los miran.
const stubApi: typeof stubHandlers = (handlers) =>
  stubHandlers({
    'GET /api/v1/workflows': () => Response.json({ items: [], next_cursor: null }),
    ...handlers,
  });

const twoWorkspaces = [
  { id: 'ws-1', name: 'Acme', role: 'owner' },
  { id: 'ws-2', name: 'Globex', role: 'viewer' },
];

function submitLogin() {
  fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'ana@example.com' } });
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'a password' } });
  fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
}

describe('signing in', () => {
  it('returns to the requested page and sends the token from then on', async () => {
    stubApi({
      [LOGIN]: async (request) => {
        expect(await request.json()).toEqual({ email: 'ana@example.com', password: 'a password' });
        return token('token-1');
      },
      [ME]: (request) => {
        expect(request.headers.get('Authorization')).toBe('Bearer token-1');
        return me(twoWorkspaces);
      },
    });
    const router = renderApp('/w/ws-2');
    expect(router.state.location.pathname).toBe('/login');

    submitLogin();

    await screen.findByDisplayValue('Globex');
    expect(router.state.location.pathname).toBe('/w/ws-2');
  });

  it.each([
    ['invalid_credentials', errorResponse(401, 'invalid_credentials'), /password is incorrect/],
    [
      'rate_limited',
      errorResponse(429, 'rate_limited', { headers: { 'Retry-After': '12' } }),
      /in 12 s/,
    ],
    ['a response without envelope', new Response(null, { status: 500 }), /unexpected response/],
  ])('explains %s and lets the user try again', async (_, response, message) => {
    stubApi({ [LOGIN]: () => response });
    renderApp('/login');

    submitLogin();

    expect((await screen.findByRole('alert')).textContent).toMatch(message);
    expect(screen.getByRole('button', { name: 'Sign in' }).getAttribute('aria-disabled')).toBe(
      'false',
    );
  });

  it('reports that the server cannot be reached', async () => {
    stubApi({ [LOGIN]: () => Promise.reject(new TypeError('Failed to fetch')) });
    renderApp('/login');

    submitLogin();

    expect((await screen.findByRole('alert')).textContent).toMatch(/could not reach the server/i);
  });

  it('does not show data of the previous user', async () => {
    signIn();
    let current = me();
    stubApi({ [ME]: () => current, [LOGIN]: () => token('token-2') });
    renderApp();
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out' }));
    await screen.findByLabelText('Email');

    current = me([{ id: 'ws-9', name: 'Initech', role: 'viewer' }]);
    submitLogin();

    await screen.findByDisplayValue('Initech');
    expect(screen.queryByText('Acme')).toBeNull();
  });
});

describe('session', () => {
  it('ends when the API rejects the token, and says so', async () => {
    signIn();
    stubApi({ [ME]: () => errorResponse(401, 'invalid_token') });
    const router = renderApp('/w/ws-1');

    await screen.findByText(/your session ended/i);
    expect(router.state.location.state).toEqual({ from: '/w/ws-1' });
    expect(getSession()).toBeNull();
    expect(sessionStorage.length).toBe(0);
  });

  it('survives a late rejection of a token that was already replaced', async () => {
    signIn();
    let reject: (response: Response) => void = () => {};
    stubApi({ [ME]: () => new Promise<Response>((resolve) => (reject = resolve)) });
    renderApp();
    await waitFor(() => expect(fetch).toHaveBeenCalled());

    act(() => startSession({ accessToken: 'token-2', expiresAt: inMinutes(30) }));
    reject(errorResponse(401, 'invalid_token'));

    await screen.findByRole('alert');
    expect(getSession()?.accessToken).toBe('token-2');
  });

  it('is renewed before it expires', async () => {
    vi.useFakeTimers();
    signIn();
    const calls = stubApi({ [ME]: () => me(), [RENEW]: () => token('token-2') });
    renderApp();
    const renewals = () => calls.mock.calls.filter(([r]) => r.url.endsWith('/renew')).length;

    await act(() => vi.advanceTimersByTimeAsync(24 * MINUTE));
    expect(renewals()).toBe(0);
    await act(() => vi.advanceTimersByTimeAsync(2 * MINUTE));

    expect(renewals()).toBe(1);
    expect(getSession()?.accessToken).toBe('token-2');
  });

  it('retries a failed renewal without signing the user out', async () => {
    vi.useFakeTimers();
    signIn();
    let failures = 1;
    stubApi({
      [ME]: () => me(),
      [RENEW]: () => (failures-- > 0 ? new Response(null, { status: 502 }) : token('token-2')),
    });
    renderApp();

    await act(() => vi.advanceTimersByTimeAsync(25 * MINUTE));
    expect(getSession()?.accessToken).toBe('token-1');
    await act(() => vi.advanceTimersByTimeAsync(MINUTE));

    expect(getSession()?.accessToken).toBe('token-2');
  });

  it('is not brought back by a renewal that finishes after signing out', async () => {
    vi.useFakeTimers();
    signIn();
    let finish: (response: Response) => void = () => {};
    stubApi({
      [ME]: () => me(),
      [RENEW]: () => new Promise<Response>((resolve) => (finish = resolve)),
    });
    renderApp();
    await act(() => vi.advanceTimersByTimeAsync(26 * MINUTE));

    act(() => endSession('signed_out'));
    finish(token('token-2'));
    await act(() => vi.advanceTimersByTimeAsync(MINUTE));

    expect(getSession()).toBeNull();
  });

  it('does not renew in a tight loop when the local clock is ahead', async () => {
    vi.useFakeTimers();
    startSession({ accessToken: 'token-1', expiresAt: inMinutes(-60) });
    const expired = { access_token: 't', token_type: 'Bearer', expires_at: inMinutes(-60) };
    const calls = stubApi({ [ME]: () => me(), [RENEW]: () => Response.json(expired) });
    renderApp();

    await act(() => vi.advanceTimersByTimeAsync(5 * MINUTE));

    const renewals = calls.mock.calls.filter(([r]) => r.url.endsWith('/renew'));
    expect(renewals.length).toBeLessThanOrEqual(10);
  });
});

describe('workspaces', () => {
  it('opens the first one and switches through the URL', async () => {
    signIn();
    stubApi({ [ME]: () => me(twoWorkspaces) });
    const router = renderApp();
    await screen.findByDisplayValue('Acme');

    fireEvent.change(screen.getByLabelText('Workspace'), { target: { value: 'ws-2' } });

    await screen.findByDisplayValue('Globex');
    expect(router.state.location.pathname).toBe('/w/ws-2');
  });

  it.each([
    ['one the user does not belong to', '/w/other', me(), 'Workspace not found'],
    ['an account without any', '/', me([]), 'No workspaces'],
  ])('handles %s', async (_, path, response, heading) => {
    signIn();
    stubApi({ [ME]: () => response });
    renderApp(path);

    await screen.findByRole('heading', { name: heading });
  });

  it('shows the request id when the account cannot be loaded, and retries', async () => {
    signIn();
    let response = errorResponse(403, 'forbidden');
    stubApi({ [ME]: () => response });
    renderApp();
    expect((await screen.findByRole('alert')).textContent).toContain('req-1');

    response = me();
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));

    await screen.findByDisplayValue('Acme');
  });
});

it('shows a page for unknown URLs', async () => {
  vi.spyOn(console, 'warn').mockImplementation(() => {});
  renderApp('/nope');
  await screen.findByRole('heading', { name: 'Page not found' });
});

describe('keyboard focus', () => {
  it('moves to the new page when following a link to it', async () => {
    signIn();
    const detail = { workflow: workflow(), latest_version: version(), published_version: null };
    stubApi({
      [ME]: () => me(),
      'GET /api/v1/workflows': () => Response.json({ items: [workflow()], next_cursor: null }),
      'GET /api/v1/workflows/wf-1': () => Response.json(detail),
      'GET /api/v1/executions': () => Response.json({ items: [], next_cursor: null }),
    });
    renderApp('/w/ws-1');
    const link = await screen.findByRole('link', { name: 'Executions of Lead intake' });

    link.focus();
    fireEvent.click(link);

    await screen.findByRole('heading', { name: 'Executions' });
    expect(document.activeElement).toBe(screen.getByRole('main'));
  });

  it('stays in the workspace selector when switching with it', async () => {
    signIn();
    stubApi({ [ME]: () => me(twoWorkspaces) });
    const router = renderApp('/w/ws-1');
    const selector = await screen.findByLabelText('Workspace');

    selector.focus();
    fireEvent.change(selector, { target: { value: 'ws-2' } });

    await waitFor(() => expect(router.state.location.pathname).toBe('/w/ws-2'));
    expect(document.activeElement).toBe(selector);
  });
});
