import { useId, useState, type SubmitEvent } from 'react';
import { useNavigate } from 'react-router';
import { ApiError, NETWORK_ERROR } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { Dialog } from '../../components/Dialog';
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
  if (!publishedVersion || !isManual) return null;
  if (!canEditWorkflows(workspace.role) || workflow.status !== 'ACTIVE') return null;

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
          onClose={() => setOpen(false)}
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
    <Dialog title={`Run ${workflow.name}`} onCancel={onClose}>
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
          <button type="button" onClick={onClose}>
            Cancel
          </button>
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
    if (error.code === NETWORK_ERROR) {
      return 'Could not reach the server. It may have started anyway: check the executions before trying again.';
    }
  }
  return error.message;
}
