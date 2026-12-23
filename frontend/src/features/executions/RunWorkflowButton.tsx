import { useId, useState, type SubmitEvent } from 'react';
import { flushSync } from 'react-dom';
import { useNavigate } from 'react-router';
import { ApiError, NETWORK_ERROR } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { Dialog } from '../../components/Dialog';
import { focusMain } from '../../lib/focus';
import { parseJson } from '../../lib/json';
import { canEditWorkflows } from '../workflows/permissions';
import type { Version, Workflow } from '../workflows/queries';
import { useWorkspace } from '../workspaces/useWorkspace';
import { executionPath } from '../workspaces/workspacePath';
import { useStartExecution } from './queries';

interface RunWorkflowButtonProps {
  workflow: Workflow;
  publishedVersion: Version | null;
  disabled?: boolean;
}

/** Only shown when the API would accept it: active, with a manual trigger published. */
export function RunWorkflowButton({
  workflow,
  publishedVersion,
  disabled = false,
}: RunWorkflowButtonProps) {
  const workspace = useWorkspace();
  const [open, setOpen] = useState(false);
  const isManual = publishedVersion?.definition.nodes?.some(
    ({ type }) => type === 'trigger.manual',
  );
  const canRun = isManual && canEditWorkflows(workspace.role) && workflow.status === 'ACTIVE';
  // Con el diálogo abierto sigue: si dejó de poder ejecutarse, ahí se explica por qué.
  if (!publishedVersion || (!canRun && !open)) return null;

  const close = () => {
    flushSync(() => setOpen(false));
    // El foco vuelve a este botón, salvo que ya no esté.
    if (!canRun) focusMain();
  };

  return (
    <>
      <button
        type="button"
        disabled={disabled}
        title={disabled ? 'It runs the published version: publish your changes first' : undefined}
        onClick={() => setOpen(true)}
      >
        Run
      </button>
      {open && (
        <RunDialog
          workspaceId={workspace.id}
          workflow={workflow}
          versionNumber={publishedVersion.version_number}
          onClose={close}
        />
      )}
    </>
  );
}

interface RunDialogProps {
  workspaceId: string;
  workflow: Workflow;
  versionNumber: number;
  onClose: () => void;
}

function RunDialog({ workspaceId, workflow, versionNumber, onClose }: RunDialogProps) {
  const navigate = useNavigate();
  const start = useStartExecution(workspaceId, workflow.id);
  const [isInvalid, setIsInvalid] = useState(false);
  const errorId = useId();
  // Cerrarlo no detendría el pedido: la ejecución arrancaría sin que se note.
  const cancel = () => {
    if (!start.isPending) onClose();
  };

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault();
    let payload: unknown;
    try {
      payload = parseJson(String(new FormData(event.currentTarget).get('payload')));
    } catch {
      setIsInvalid(true);
      return;
    }
    start.mutate(payload, {
      onSuccess: ({ execution_id: id }) => void navigate(executionPath(workspaceId, id)),
    });
  };

  return (
    <Dialog title={`Run ${workflow.name}`} onCancel={cancel}>
      <form className="form" onSubmit={submit}>
        <p>Runs version {versionNumber}, the published one.</p>
        <label className="field">
          Payload (JSON)
          <textarea
            name="payload"
            rows={8}
            defaultValue="{}"
            spellCheck={false}
            aria-invalid={isInvalid}
            aria-describedby={errorId}
            onChange={() => setIsInvalid(false)}
          />
        </label>
        <p id={errorId} className="error" hidden={!isInvalid}>
          Enter a valid JSON value, such as {'{"name": "Ana"}'}.
        </p>
        {start.error && (
          <p role="alert" className="error">
            {startErrorMessage(start.error)}
          </p>
        )}
        <div className="actions">
          <ActionButton unavailable={start.isPending} onClick={cancel}>
            Cancel
          </ActionButton>
          <ActionButton type="submit" className="primary" unavailable={start.isPending}>
            {start.isPending ? 'Starting…' : 'Run'}
          </ActionButton>
        </div>
      </form>
    </Dialog>
  );
}

function startErrorMessage(error: Error): string {
  if (error instanceof ApiError) {
    if (error.code === 'workflow_not_active') return 'This workflow is no longer active.';
    if (error.code === 'trigger_mismatch') {
      return 'The published version no longer starts with a manual trigger.';
    }
    if (error.code === 'body_too_large') return 'The payload is too large: the limit is 256 KiB.';
    if (error.status === 403) return 'Your role in this workspace does not allow this.';
    // El pedido pudo llegar aunque la respuesta no: repetirlo a ciegas duplicaría la ejecución.
    if (error.code === NETWORK_ERROR || error.status === 502 || error.status === 504) {
      return 'The server did not answer. It may have started anyway: check the executions before trying again.';
    }
  }
  return error.message;
}
