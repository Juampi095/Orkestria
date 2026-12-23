import { useState } from 'react';
import { apiUrl } from '../../api/client';
import { ApiError } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { CopyField } from '../../components/CopyField';
import { Dialog } from '../../components/Dialog';
import { focusMain } from '../../lib/focus';
import { formatDateTime } from '../../lib/time';
import { canEditWorkflows } from '../workflows/permissions';
import { useWorkspace } from '../workspaces/useWorkspace';
import { useRotateWebhook, useWebhook } from './queries';

interface WebhookSettingsProps {
  workflowId: string;
  readOnly: boolean;
}

/** URL and secret of the workflow's webhook. They are not part of the graph: no need to save. */
export function WebhookSettings({ workflowId, readOnly }: WebhookSettingsProps) {
  const { role } = useWorkspace();
  if (!canEditWorkflows(role)) {
    return <p className="muted">Only owners and editors can see the webhook’s URL.</p>;
  }
  return <Settings workflowId={workflowId} readOnly={readOnly} />;
}

function Settings({ workflowId, readOnly }: WebhookSettingsProps) {
  const workspace = useWorkspace();
  const { data: webhook, error, refetch } = useWebhook(workspace.id, workflowId);
  const rotate = useRotateWebhook(workspace.id, workflowId);
  const [confirming, setConfirming] = useState(false);

  if (webhook === undefined) {
    return error ? (
      <div role="alert" className="form">
        <p className="error">Could not load the webhook.</p>
        <button
          type="button"
          onClick={() => {
            void refetch();
            focusMain();
          }}
        >
          Try again
        </button>
      </div>
    ) : (
      <p role="status">Loading…</p>
    );
  }

  const createSecret = () => rotate.mutate(undefined, { onSettled: () => setConfirming(false) });
  const cancelReplace = () => {
    if (!rotate.isPending) setConfirming(false);
  };
  return (
    <div className="form">
      {webhook ? (
        <>
          <CopyField label="Webhook URL" value={apiUrl(webhook.path)} />
          <p className="muted">
            Secret created{' '}
            <time dateTime={webhook.updated_at}>{formatDateTime(webhook.updated_at)}</time>
            {!webhook.enabled && ' · disabled'}
          </p>
        </>
      ) : (
        <p>It needs a URL and a secret so another system can start this workflow.</p>
      )}
      {!readOnly && (
        <ActionButton
          unavailable={rotate.isPending}
          onClick={() => (webhook ? setConfirming(true) : createSecret())}
        >
          {webhook ? 'Replace secret' : 'Create webhook'}
        </ActionButton>
      )}
      {rotate.error && (
        <p role="alert" className="error">
          {rotateErrorMessage(rotate.error)}
        </p>
      )}
      {/* Bloquea la página: con otro nodo elegido, este panel se va y el secreto se perdería. */}
      {rotate.isPending && !confirming && (
        <Dialog title="Creating the webhook" onCancel={() => {}}>
          <p role="status">Its secret will appear here…</p>
        </Dialog>
      )}
      {confirming && (
        <Dialog title="Replace the secret?" onCancel={cancelReplace}>
          <div className="form">
            <p>
              The current secret stops working at once: calls that use it are rejected until you
              update the sender. The URL does not change.
            </p>
            <div className="actions">
              <ActionButton unavailable={rotate.isPending} onClick={cancelReplace}>
                Cancel
              </ActionButton>
              <ActionButton
                className="danger"
                unavailable={rotate.isPending}
                onClick={createSecret}
              >
                {rotate.isPending ? 'Replacing…' : 'Replace secret'}
              </ActionButton>
            </div>
          </div>
        </Dialog>
      )}
      {rotate.data && (
        <Dialog title="Copy the secret now" onCancel={rotate.reset}>
          <div className="form">
            <p>It is shown only this once. If you lose it, you will have to replace it.</p>
            <CopyField label="Secret" value={rotate.data.secret} />
            <p>
              Send it in the <code>X-Orkestria-Webhook-Secret</code> header of a POST with a JSON
              body.
            </p>
            <div className="actions">
              <button type="button" className="primary" onClick={rotate.reset}>
                I copied it
              </button>
            </div>
          </div>
        </Dialog>
      )}
    </div>
  );
}

function rotateErrorMessage(error: Error): string {
  if (error instanceof ApiError) {
    if (error.code === 'workflow_archived') return 'This workflow was archived.';
    if (error.status === 403) return 'Your role in this workspace does not allow this.';
  }
  return error.message;
}
