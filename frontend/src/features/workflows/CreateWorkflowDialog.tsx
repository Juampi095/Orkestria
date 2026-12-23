import { useId, type SubmitEvent } from 'react';
import { useNavigate } from 'react-router';
import { ApiError } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { Dialog } from '../../components/Dialog';
import { workflowPath } from '../workspaces/workspacePath';
import { useCreateWorkflow } from './queries';

// Límites del API (docs/api/openapi.yaml).
const MAX_NAME_LENGTH = 100;
const MAX_DESCRIPTION_LENGTH = 1000;

interface CreateWorkflowDialogProps {
  workspaceId: string;
  onClose: () => void;
}

export function CreateWorkflowDialog({ workspaceId, onClose }: CreateWorkflowDialogProps) {
  const navigate = useNavigate();
  const create = useCreateWorkflow(workspaceId);
  const nameErrorId = useId();
  const descriptionErrorId = useId();
  const nameError = problemAt(create.error, '/name');
  const descriptionError = problemAt(create.error, '/description');

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    create.mutate(
      { name: String(form.get('name')), description: String(form.get('description')) },
      { onSuccess: ({ workflow }) => void navigate(workflowPath(workspaceId, workflow.id)) },
    );
  };

  return (
    <Dialog title="New workflow" onCancel={onClose}>
      <form className="form" onSubmit={submit}>
        <label className="field">
          Name
          <input
            name="name"
            required
            maxLength={MAX_NAME_LENGTH}
            aria-invalid={nameError !== undefined}
            aria-describedby={nameErrorId}
          />
        </label>
        <p id={nameErrorId} className="error" hidden={!nameError}>
          {nameError}
        </p>
        <label className="field">
          Description (optional)
          <textarea
            name="description"
            rows={3}
            maxLength={MAX_DESCRIPTION_LENGTH}
            aria-invalid={descriptionError !== undefined}
            aria-describedby={descriptionErrorId}
          />
        </label>
        <p id={descriptionErrorId} className="error" hidden={!descriptionError}>
          {descriptionError}
        </p>
        {create.error && !nameError && !descriptionError && (
          <p role="alert" className="error">
            {create.error.message}
          </p>
        )}
        <div className="actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <ActionButton type="submit" className="primary" unavailable={create.isPending}>
            {create.isPending ? 'Creating…' : 'Create'}
          </ActionButton>
        </div>
      </form>
    </Dialog>
  );
}

function problemAt(error: Error | null, path: string): string | undefined {
  if (!(error instanceof ApiError)) return undefined;
  return error.details.find((problem) => problem.path === path)?.message;
}
