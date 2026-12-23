import { useCallback } from 'react';
import { useBeforeUnload, useBlocker } from 'react-router';
import { Dialog } from '../../components/Dialog';

/** Mounted while there are unsaved changes: asks before leaving the page. */
export function UnsavedChangesGuard({ onDiscard }: { onDiscard: () => void }) {
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) => currentLocation.pathname !== nextLocation.pathname,
  );
  // Cerrar o recargar la pestaña no pasa por el router: pregunta el navegador.
  useBeforeUnload(useCallback((event) => event.preventDefault(), []));

  if (blocker.state !== 'blocked') return null;
  return (
    <Dialog title="Leave without saving?" onCancel={() => blocker.reset()}>
      <div className="form">
        <p>Your changes to this workflow will be lost.</p>
        <div className="actions">
          <button type="button" onClick={() => blocker.reset()}>
            Keep editing
          </button>
          <button
            type="button"
            className="danger"
            onClick={() => {
              onDiscard();
              blocker.proceed();
            }}
          >
            Leave
          </button>
        </div>
      </div>
    </Dialog>
  );
}
