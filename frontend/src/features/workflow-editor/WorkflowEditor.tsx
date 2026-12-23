import '@xyflow/react/style.css';
import { Background, Controls, ReactFlow, type ReactFlowInstance } from '@xyflow/react';
import { useRef, useState, type KeyboardEvent } from 'react';
import { Link } from 'react-router';
import { ApiError } from '../../api/errors';
import { ActionButton } from '../../components/ActionButton';
import { isSameJson } from '../../lib/json';
import { canEditWorkflows } from '../workflows/permissions';
import { RunWorkflowButton } from '../executions/RunWorkflowButton';
import type { Version, Workflow } from '../workflows/queries';
import { StatusBadge } from '../workflows/StatusBadge';
import { useWorkspace } from '../workspaces/useWorkspace';
import { executionsPath } from '../workspaces/workspacePath';
import { readDraft, removeDraft, useStoredDraft } from './draft';
import {
  addNode,
  canConnect,
  connect,
  disconnect,
  openBranches,
  removeNode,
  removeSelected,
  selectNode,
  setConfig,
  toDefinition,
  toGraph,
  type EditorEdge,
  type EditorNode,
} from './graph';
import type { NodeType } from './nodeCatalog';
import { NodePalette } from './NodePalette';
import { NodePanel } from './NodePanel';
import { locateProblems } from './problems';
import { useSubmitDefinition } from './queries';
import { UnsavedChangesGuard } from './UnsavedChangesGuard';
import styles from './WorkflowEditor.module.css';
import { WorkflowNode } from './WorkflowNode';

// Fuera del componente: con un objeto nuevo en cada render, React Flow remontaría los nodos.
const nodeTypes = { workflow: WorkflowNode };

interface WorkflowEditorProps {
  userId: string;
  workflow: Workflow;
  latestVersion: Version;
  publishedVersion: Version | null;
}

/**
 * The graph is local state, loaded once: a background refetch must not replace
 * what the user is editing.
 */
export function WorkflowEditor({
  userId,
  workflow,
  latestVersion,
  publishedVersion,
}: WorkflowEditorProps) {
  const workspace = useWorkspace();
  const readOnly = workflow.status === 'ARCHIVED' || !canEditWorkflows(workspace.role);
  const [recovered, setRecovered] = useState(() =>
    readOnly ? null : readDraft(workflow.id, userId),
  );
  const [graph, setGraph] = useState(() =>
    toGraph(recovered?.definition ?? latestVersion.definition),
  );
  const [saved, setSaved] = useState(recovered?.base ?? latestVersion);
  const [canvas, setCanvas] = useState<ReactFlowInstance<EditorNode, EditorEdge>>();
  // Recibe el foco cuando desaparece lo que lo tenía: un nodo borrado o un aviso.
  const canvasElement = useRef<HTMLDivElement>(null);
  const submission = useSubmitDefinition(workspace.id, workflow.id, (version) => {
    setSaved(version);
    setRecovered(null);
  });

  const definition = toDefinition(graph);
  const isDirty = !isSameJson(definition, toDefinition(toGraph(saved.definition)));
  useStoredDraft(workflow.id, isDirty ? { userId, base: saved, definition } : null, readOnly);
  const isPublished = !isDirty && publishedVersion?.id === saved.id;
  const newerVersion = latestVersion.version_number > saved.version_number ? latestVersion : null;

  const problems = submission.variables
    ? locateProblems(submission.error, submission.variables.definition)
    : [];
  const invalidNodes = new Set(problems.map(({ nodeId }) => nodeId));
  const nodes = graph.nodes.map((node) => ({
    ...node,
    data: {
      ...node.data,
      hasProblems: invalidNodes.has(node.id),
      openBranches: openBranches(node, graph.edges),
    },
  }));
  const selected = graph.nodes.filter((node) => node.selected);
  const [selectedNode] = selected;

  const submit = (publish: boolean) =>
    submission.mutate({
      definition,
      savedVersionId: isDirty ? null : saved.id,
      latestKnown: Math.max(saved.version_number, latestVersion.version_number),
      publish,
    });
  const unseenVersion = submission.data?.unseenVersion;

  const load = (version: Version) => {
    setGraph(toGraph(version.definition));
    setSaved(version);
    setRecovered(null);
    submission.reset();
    canvasElement.current?.focus();
  };

  const deleteSelected = (event: KeyboardEvent) => {
    if (event.key !== 'Backspace' && event.key !== 'Delete') return;
    if (![...graph.nodes, ...graph.edges].some((element) => element.selected)) return;
    setGraph(removeSelected);
    canvasElement.current?.focus();
  };

  const add = (type: NodeType) => {
    const next = addNode(graph, type);
    setGraph(next);
    // Puede caer fuera de lo que se ve del lienzo.
    const position = next.nodes.at(-1)?.position;
    if (position) void canvas?.setCenter(position.x, position.y, { zoom: canvas.getZoom() });
  };

  return (
    <>
      <title>{`${workflow.name} · Orkestria`}</title>
      {isDirty && !readOnly && <UnsavedChangesGuard onDiscard={() => removeDraft(workflow.id)} />}
      <div className={styles.toolbar}>
        <h1>{workflow.name}</h1>
        <StatusBadge status={workflow.status} />
        <p role="status" className="muted">
          {versionSummary(saved, publishedVersion, isDirty)}
        </p>
        <div className="actions">
          <Link to={executionsPath(workspace.id, workflow.id)} className="button">
            Executions
          </Link>
          <RunWorkflowButton
            workflow={workflow}
            publishedVersion={publishedVersion}
            disabled={isDirty || submission.isPending}
          />
          {!readOnly && (
            <>
              <ActionButton
                unavailable={!isDirty || submission.isPending}
                onClick={() => submit(false)}
              >
                Save
              </ActionButton>
              <ActionButton
                className="primary"
                unavailable={isPublished || submission.isPending}
                onClick={() => submit(true)}
              >
                {isDirty ? 'Save and publish' : 'Publish'}
              </ActionButton>
            </>
          )}
        </div>
      </div>

      {readOnly && isDirty && (
        <div role="alert" className={styles.message}>
          <p>
            {workflow.status === 'ARCHIVED'
              ? 'This workflow was archived, so your changes can no longer be saved.'
              : 'Your role changed, so your changes can no longer be saved. They are kept in this tab in case you can edit again.'}
          </p>
        </div>
      )}
      {typeof unseenVersion === 'number' && (
        <div role="alert" className={styles.message}>
          <p>
            Version {unseenVersion} was saved while you were editing. Yours was saved after it,
            without those changes
            {submission.variables?.publish
              ? ', and was not published. Publish it if that is fine.'
              : '.'}
          </p>
        </div>
      )}
      {recovered && isDirty && (
        <div role="alert" className={styles.message}>
          <p>Your unsaved changes were recovered.</p>
          <button type="button" onClick={() => load(latestVersion)}>
            Discard them
          </button>
        </div>
      )}
      {newerVersion && !submission.isPending && (
        <div role="alert" className={styles.message}>
          <p>
            Version {newerVersion.version_number} was saved after the one you are viewing.
            {!readOnly && ' If you save, yours becomes the latest, without those changes.'}
          </p>
          <button type="button" onClick={() => load(newerVersion)}>
            {isDirty ? 'Discard my changes and load it' : 'Load it'}
          </button>
        </div>
      )}
      {submission.error && (
        <div role="alert" className={styles.message}>
          <p className="error">{submissionErrorMessage(submission.error)}</p>
          {problems.length > 0 && (
            <ul>
              {problems.map(({ nodeId, field, message }, index) => (
                <li key={index}>
                  {nodeId !== null && graph.nodes.some(({ id }) => id === nodeId) && (
                    <button
                      type="button"
                      onClick={() => setGraph((current) => selectNode(current, nodeId))}
                    >
                      {nodeId}
                    </button>
                  )}{' '}
                  {field && <code>{field}: </code>}
                  {message}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      <div className={styles.workspace}>
        {!readOnly && <NodePalette nodes={graph.nodes} onAdd={add} />}
        <div
          ref={canvasElement}
          role="group"
          aria-label="Workflow graph"
          tabIndex={-1}
          className={styles.canvas}
          onKeyDown={readOnly ? undefined : deleteSelected}
        >
          <ReactFlow<EditorNode, EditorEdge>
            nodes={nodes}
            edges={graph.edges}
            nodeTypes={nodeTypes}
            onInit={setCanvas}
            onNodesChange={(changes) =>
              setGraph((current) => ({ ...current, nodes: changes.applyTo(current.nodes) }))
            }
            onEdgesChange={(changes) =>
              setGraph((current) => ({ ...current, edges: changes.applyTo(current.edges) }))
            }
            onConnect={(connection) => setGraph((current) => connect(current, connection))}
            isValidConnection={(connection) => canConnect(connection, graph)}
            nodesDraggable={!readOnly}
            nodesConnectable={!readOnly}
            // Escucha en todo el documento: borraría el nodo aunque el foco esté en el panel.
            deleteKeyCode={null}
            // Con el mínimo por defecto (0.5), en un teléfono no entran ni tres nodos.
            minZoom={0.2}
            fitView
            fitViewOptions={{ maxZoom: 1 }}
          >
            <Background />
            <Controls showInteractive={false} />
          </ReactFlow>
        </div>
        <aside aria-label="Selected node" className={styles.panel}>
          {selectedNode && selected.length === 1 ? (
            <NodePanel
              key={selectedNode.id}
              workflowId={workflow.id}
              node={selectedNode}
              graph={graph}
              readOnly={readOnly}
              onConnect={(port, target) =>
                setGraph((current) => {
                  const freed = disconnect(current, selectedNode.id, port);
                  if (target === null) return freed;
                  return connect(freed, { source: selectedNode.id, sourceHandle: port, target });
                })
              }
              onConfigChange={(config) =>
                setGraph((current) => setConfig(current, selectedNode.id, config))
              }
              onDelete={() => {
                setGraph((current) => removeNode(current, selectedNode.id));
                canvasElement.current?.focus();
              }}
            />
          ) : (
            <p className="muted">
              {graph.nodes.length === 0
                ? 'Start by adding a trigger.'
                : 'Select a node to see its details.'}
            </p>
          )}
        </aside>
      </div>
    </>
  );
}

function versionSummary(saved: Version, published: Version | null, isDirty: boolean): string {
  const current = isDirty ? 'Unsaved changes' : `Version ${saved.version_number}`;
  if (!published) return `${current} · never published`;
  if (!isDirty && published.id === saved.id) return `${current} · published`;
  return `${current} · version ${published.version_number} is published`;
}

function submissionErrorMessage(error: Error): string {
  if (error instanceof ApiError) {
    if (error.code === 'validation_failed') return 'Fix these problems and try again:';
    if (error.code === 'workflow_archived' || error.code === 'invalid_transition') {
      return 'This workflow was archived and can no longer change.';
    }
    if (error.status === 403) return 'Your role in this workspace does not allow this.';
  }
  return error.message;
}
