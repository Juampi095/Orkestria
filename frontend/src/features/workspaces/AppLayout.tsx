import { useEffect, useRef } from 'react';
import { Link, Navigate, Outlet, useLocation, useNavigate, useParams } from 'react-router';
import { ErrorNotice } from '../../components/ErrorNotice';
import { useCurrentUser } from '../auth/queries';
import styles from './AppLayout.module.css';
import type { Workspace } from './useWorkspace';
import { workspacePath } from './workspacePath';

/**
 * Shell of the signed-in app. The workspace comes from the URL, so a link or a
 * refresh keeps it and two tabs can work on different ones.
 */
export function AppLayout() {
  const { workspaceId } = useParams();
  const { pathname } = useLocation();
  const main = useRef<HTMLElement>(null);
  const navigate = useNavigate();
  const { data, error, refetch } = useCurrentUser();

  // El link que se siguió ya no está, y con él se fue el foco: sigue en la página nueva.
  // Si el foco no se perdió (el selector de workspace), se queda donde estaba.
  useEffect(() => {
    if (document.activeElement === document.body) main.current?.focus();
  }, [pathname]);

  if (!data) {
    return (
      <main className={styles.content}>
        {error ? (
          <ErrorNotice
            title="Could not load your account"
            error={error}
            onRetry={() => void refetch()}
          />
        ) : (
          <p role="status">Loading…</p>
        )}
      </main>
    );
  }

  const { user, workspaces } = data;
  const [firstWorkspace] = workspaces;
  if (!workspaceId && firstWorkspace) {
    return <Navigate to={workspacePath(firstWorkspace.id)} replace />;
  }
  const workspace = workspaces.find(({ id }) => id === workspaceId);

  return (
    <>
      <header className={styles.header}>
        <Link to="/" className={styles.brand}>
          Orkestria
        </Link>
        {workspace && (
          <select
            aria-label="Workspace"
            value={workspace.id}
            onChange={(event) => void navigate(workspacePath(event.target.value))}
          >
            {workspaces.map(({ id, name }) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        )}
        <span className={styles.user}>{user.email}</span>
        <button type="button" onClick={() => void navigate('/logout')}>
          Sign out
        </button>
      </header>
      <main ref={main} tabIndex={-1} className={styles.content}>
        {workspace ? (
          // La clave descarta el estado de la pantalla (diálogos, errores) al cambiar de workspace.
          <Outlet key={workspace.id} context={workspace satisfies Workspace} />
        ) : workspaceId ? (
          <div className="notice">
            <h1>Workspace not found</h1>
            <p>It does not exist, or you are not a member of it.</p>
            <Link to="/">Go to your workspace</Link>
          </div>
        ) : (
          <div className="notice">
            <h1>No workspaces</h1>
            <p>Your account does not belong to a workspace yet.</p>
          </div>
        )}
      </main>
    </>
  );
}
