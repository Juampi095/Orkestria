import '@xyflow/react/style.css';
import { Background, Controls, ReactFlow, type ReactFlowInstance } from '@xyflow/react';
import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { isSameJson } from '../../lib/json';
import { canEditWorkflows } from '../workflows/permissions';
import type { Workflow } from '../workflows/queries';
import { StatusBadge } from '../workflows/StatusBadge';
import { useWorkspace } from '../workspaces/useWorkspace';
import { readDraft, removeDraft, useStoredDraft } from './draft';
import {
  addNode,
  canConnect,
  connect,
  disconnect,
  openBranches,
  removeNode,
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
import { useSubmitDefinition, type Version } from './queries';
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
  const submission = useSubmitDefinition(workspace.id, workflow.id, (version) => {
    setSaved(version);
    setRecovered(null);
  });

  const definition = toDefinition(graph);
  const isDirty = !isSameJson(definition, toDefinition(toGraph(saved.definition)));
  useStoredDraft(workflow.id, isDirty && !readOnly ? { userId, base: saved, definition } : null);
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
    submission.mutate({ definition, savedVersionId: isDirty ? null : saved.id, publish });

  const load = (version: Version) => {
    setGraph(toGraph(version.definition));
    setSaved(version);
    setRecovered(null);
    submission.reset();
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
        {!readOnly && (
          <div className="actions">
            <button
              type="button"
              disabled={!isDirty || submission.isPending}
              onClick={() => submit(false)}
            >
              Save
            </button>
            <button
              type="button"
              className="primary"
              disabled={isPublished || submission.isPending}
              onClick={() => submit(true)}
            >
              {isDirty ? 'Save and publish' : 'Publish'}
            </button>
          </div>
        )}
      </div>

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
        <div className={styles.canvas}>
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
            deleteKeyCode={readOnly ? null : ['Backspace', 'Delete']}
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
              onDelete={() => setGraph((current) => removeNode(current, selectedNode.id))}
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
