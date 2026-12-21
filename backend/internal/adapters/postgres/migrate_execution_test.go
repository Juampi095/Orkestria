package postgres

import (
	"context"
	"slices"
	"testing"
)

// Fixtures del esquema de ejecución. Reusan userID/workspaceID/workflowA/B y
// sus versiones de migrate_test.go, y otherWorkspaceID de workflow_repository_test.go.
const (
	endpointA  = "00000000-0000-0000-0000-0000000000e1"
	endpointB  = "00000000-0000-0000-0000-0000000000e2"
	executionA = "00000000-0000-0000-0000-0000000000f1"
	executionB = "00000000-0000-0000-0000-0000000000f2"
	nodeExecA  = "00000000-0000-0000-0000-000000000101"
	nodeExecB  = "00000000-0000-0000-0000-000000000102"
	publicIDA  = "AAAAAAAAAAAAAAAAAAAAAA"
	publicIDB  = "BBBBBBBBBBBBBBBBBBBBBB"
	secretHash = `'\x` + "0000000000000000000000000000000000000000000000000000000000000000" + `'`
)

// insertExecution arma un INSERT de ejecución manual con las columnas que
// cambian entre casos.
func insertExecution(status, columns, values string) string {
	return `INSERT INTO workflow_executions (workspace_id, workflow_id, workflow_version_id, trigger_type, trigger_payload, status` + columns + `)
		VALUES ('` + workspaceID + `', '` + workflowA + `', '` + versionA1 + `', 'manual', '{}', '` + status + `'` + values + `)`
}

func insertNode(nodeID, status, extra, extraValues string) string {
	return `INSERT INTO node_executions (execution_id, node_id, node_type, status, input_data` + extra + `)
		VALUES ('` + executionA + `', '` + nodeID + `', 'data.transform', '` + status + `', '{}'` + extraValues + `)`
}

func TestExecutionSchemaConstraints(t *testing.T) {
	pool := migratedTestDatabase(t)
	ctx := context.Background()

	fixtures := []string{
		`INSERT INTO users (id, email, password_hash) VALUES ('` + userID + `', 'ana@example.com', 'x')`,
		`INSERT INTO workspaces (id, name) VALUES ('` + workspaceID + `', 'Acme'), ('` + otherWorkspaceID + `', 'Globex')`,
		`INSERT INTO workflows (id, workspace_id, name, status, created_by) VALUES
			('` + workflowA + `', '` + workspaceID + `', 'A', 'DRAFT', '` + userID + `'),
			('` + workflowB + `', '` + workspaceID + `', 'B', 'DRAFT', '` + userID + `')`,
		`INSERT INTO workflow_versions (id, workflow_id, version_number, schema_version, definition, created_by) VALUES
			('` + versionA1 + `', '` + workflowA + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `'),
			('` + versionB1 + `', '` + workflowB + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `')`,
		`INSERT INTO workflow_webhook_endpoints (id, workspace_id, workflow_id, public_id, secret_hash) VALUES
			('` + endpointA + `', '` + workspaceID + `', '` + workflowA + `', '` + publicIDA + `', ` + secretHash + `),
			('` + endpointB + `', '` + workspaceID + `', '` + workflowB + `', '` + publicIDB + `', ` + secretHash + `)`,
		`INSERT INTO workflow_executions (id, workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, trigger_payload, idempotency_key, status) VALUES
			('` + executionA + `', '` + workspaceID + `', '` + workflowA + `', '` + versionA1 + `', '` + endpointA + `', 'webhook', '{}', 'key-1', 'QUEUED'),
			('` + executionB + `', '` + workspaceID + `', '` + workflowB + `', '` + versionB1 + `', NULL, 'manual', '{}', NULL, 'QUEUED')`,
		`INSERT INTO node_executions (id, execution_id, node_id, node_type, status, input_data) VALUES
			('` + nodeExecA + `', '` + executionA + `', 'trigger_01', 'trigger.webhook', 'QUEUED', '{}'),
			('` + nodeExecB + `', '` + executionB + `', 'trigger_01', 'trigger.manual', 'QUEUED', '{}')`,
		`INSERT INTO execution_jobs (node_execution_id, status) VALUES ('` + nodeExecA + `', 'QUEUED'), ('` + nodeExecB + `', 'QUEUED')`,
		`INSERT INTO execution_events (execution_id, node_execution_id, event_type) VALUES
			('` + executionA + `', NULL, 'execution.queued'),
			('` + executionA + `', '` + nodeExecA + `', 'node.queued')`,
	}
	for _, stmt := range fixtures {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("fixture failed: %v\n%s", err, stmt)
		}
	}

	assertStatements(t, pool, []constraintCase{
		// --- webhooks ---
		{
			name:         "public id must be 22 base64url characters",
			stmt:         `UPDATE workflow_webhook_endpoints SET public_id = 'short' WHERE id = '` + endpointA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "secret hash must be a SHA-256",
			stmt:         `UPDATE workflow_webhook_endpoints SET secret_hash = '\x00' WHERE id = '` + endpointA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "public id is unique",
			stmt:         `UPDATE workflow_webhook_endpoints SET public_id = '` + publicIDB + `' WHERE id = '` + endpointA + `'`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "one webhook per workflow",
			stmt:         `INSERT INTO workflow_webhook_endpoints (workspace_id, workflow_id, public_id, secret_hash) VALUES ('` + workspaceID + `', '` + workflowA + `', 'CCCCCCCCCCCCCCCCCCCCCC', ` + secretHash + `)`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "webhook workspace must match its workflow",
			stmt:         `UPDATE workflow_webhook_endpoints SET workspace_id = '` + otherWorkspaceID + `' WHERE id = '` + endpointA + `'`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		// --- ejecuciones ---
		{
			name:         "execution webhook must belong to its workflow",
			stmt:         `UPDATE workflow_executions SET webhook_endpoint_id = '` + endpointB + `' WHERE id = '` + executionA + `'`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		{
			name:         "execution workspace must match its workflow",
			stmt:         `UPDATE workflow_executions SET workspace_id = '` + otherWorkspaceID + `' WHERE id = '` + executionB + `'`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		{
			name:         "executed version must belong to the workflow",
			stmt:         `UPDATE workflow_executions SET workflow_version_id = '` + versionA1 + `' WHERE id = '` + executionB + `'`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		{
			name:         "unknown execution status",
			stmt:         `UPDATE workflow_executions SET status = 'PAUSED' WHERE id = '` + executionB + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "unknown trigger type",
			stmt:         `UPDATE workflow_executions SET trigger_type = 'cron' WHERE id = '` + executionB + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "manual execution cannot reference a webhook",
			stmt:         insertExecution("QUEUED", `, webhook_endpoint_id`, `, '`+endpointA+`'`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "webhook execution needs its endpoint",
			stmt:         `UPDATE workflow_executions SET trigger_type = 'webhook' WHERE id = '` + executionB + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "idempotency key only for webhooks",
			stmt:         insertExecution("QUEUED", `, idempotency_key`, `, 'key-1'`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "idempotency key cannot be empty",
			stmt:         `UPDATE workflow_executions SET idempotency_key = '' WHERE id = '` + executionA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name: "same idempotency key on the same endpoint is a duplicate",
			stmt: `INSERT INTO workflow_executions (workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, trigger_payload, idempotency_key, status)
				VALUES ('` + workspaceID + `', '` + workflowA + `', '` + versionA1 + `', '` + endpointA + `', 'webhook', '{}', 'key-1', 'QUEUED')`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name: "same idempotency key on another endpoint works",
			stmt: `INSERT INTO workflow_executions (workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, trigger_payload, idempotency_key, status)
				VALUES ('` + workspaceID + `', '` + workflowB + `', '` + versionB1 + `', '` + endpointB + `', 'webhook', '{}', 'key-1', 'QUEUED')`,
		},
		{
			name: "webhook executions without a key are not deduplicated",
			stmt: `INSERT INTO workflow_executions (workspace_id, workflow_id, workflow_version_id, webhook_endpoint_id, trigger_type, trigger_payload, status)
				VALUES ('` + workspaceID + `', '` + workflowA + `', '` + versionA1 + `', '` + endpointA + `', 'webhook', '{}', 'QUEUED'),
				       ('` + workspaceID + `', '` + workflowA + `', '` + versionA1 + `', '` + endpointA + `', 'webhook', '{}', 'QUEUED')`,
		},
		{
			name:         "running execution needs started_at",
			stmt:         insertExecution("RUNNING", ``, ``),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "terminal execution needs finished_at",
			stmt:         insertExecution("SUCCEEDED", `, started_at`, `, now()`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "non terminal execution cannot have finished_at",
			stmt:         insertExecution("QUEUED", `, finished_at`, `, now()`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "cancel requested needs its timestamp",
			stmt:         insertExecution("CANCEL_REQUESTED", `, started_at`, `, now()`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "only succeeded executions have a final output",
			stmt:         insertExecution("FAILED", `, started_at, finished_at, final_output`, `, now(), now(), '{}'`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name: "an execution cancelled while queued never started",
			stmt: insertExecution("CANCELLED", `, finished_at`, `, now()`),
		},
		{
			name: "a succeeded execution with its output works",
			stmt: insertExecution("SUCCEEDED", `, started_at, finished_at, final_output`, `, now(), now(), '{"ok": true}'`),
		},
		// --- nodos ---
		{
			name:         "node runs at most once per execution",
			stmt:         insertNode("trigger_01", "QUEUED", ``, ``),
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "unknown node status",
			stmt:         insertNode("n1", "SKIPPED", ``, ``),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "succeeded node needs its output",
			stmt:         insertNode("n1", "SUCCEEDED", `, finished_at`, `, now()`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "only succeeded nodes have an output",
			stmt:         insertNode("n1", "RUNNING", `, output_data`, `, '{}'`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "failed node needs its error",
			stmt:         insertNode("n1", "FAILED", `, finished_at`, `, now()`),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "terminal node needs finished_at",
			stmt:         insertNode("n1", "CANCELLED", ``, ``),
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name: "a node waiting for a retry keeps its last error",
			stmt: insertNode("n1", "RETRY_WAIT", `, attempt_count, error_data`, `, 1, '{"code": "timeout"}'`),
		},
		// --- jobs ---
		{
			name:         "one job per node execution",
			stmt:         `INSERT INTO execution_jobs (node_execution_id, status) VALUES ('` + nodeExecA + `', 'QUEUED')`,
			wantSQLState: sqlStateUniqueViolation,
		},
		{
			name:         "running job needs a lease",
			stmt:         `UPDATE execution_jobs SET status = 'RUNNING' WHERE node_execution_id = '` + nodeExecA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "running job needs both lease fields",
			stmt:         `UPDATE execution_jobs SET status = 'RUNNING', locked_by = 'w1' WHERE node_execution_id = '` + nodeExecA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "queued job cannot keep a lease",
			stmt:         `UPDATE execution_jobs SET locked_by = 'w1', locked_until = now() WHERE node_execution_id = '` + nodeExecA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "unknown job status",
			stmt:         `UPDATE execution_jobs SET status = 'FAILED' WHERE node_execution_id = '` + nodeExecA + `'`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name: "taking a job sets status and lease together",
			stmt: `UPDATE execution_jobs SET status = 'RUNNING', locked_by = 'w1', locked_until = now() + interval '60 seconds', attempt_count = 1
				WHERE node_execution_id = '` + nodeExecA + `'`,
		},
		// --- eventos ---
		{
			name:         "event node must belong to the same execution",
			stmt:         `INSERT INTO execution_events (execution_id, node_execution_id, event_type) VALUES ('` + executionA + `', '` + nodeExecB + `', 'node.queued')`,
			wantSQLState: sqlStateForeignKeyViolation,
		},
		{
			name:         "event type is namespaced",
			stmt:         `INSERT INTO execution_events (execution_id, event_type) VALUES ('` + executionA + `', 'Started')`,
			wantSQLState: sqlStateCheckViolation,
		},
		{
			name:         "event payload is an object",
			stmt:         `INSERT INTO execution_events (execution_id, event_type, payload) VALUES ('` + executionA + `', 'execution.started', '[]')`,
			wantSQLState: sqlStateCheckViolation,
		},
		// --- retención y borrado ---
		{
			name:         "an executed version cannot be deleted",
			stmt:         `DELETE FROM workflow_versions WHERE id = '` + versionB1 + `'`,
			wantSQLState: sqlStateRestrictViolation,
		},
		{
			name:         "a webhook with executions cannot be deleted",
			stmt:         `DELETE FROM workflow_webhook_endpoints WHERE id = '` + endpointA + `'`,
			wantSQLState: sqlStateRestrictViolation,
		},
	})

	t.Run("deleting an execution removes its nodes, jobs and events", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `DELETE FROM workflow_executions WHERE id = $1`, executionA); err != nil {
			t.Fatalf("delete execution: %v", err)
		}
		var left int
		err := pool.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM node_executions WHERE execution_id = $1)
			     + (SELECT count(*) FROM execution_jobs WHERE node_execution_id = $2)
			     + (SELECT count(*) FROM execution_events WHERE execution_id = $1)`,
			executionA, nodeExecA).Scan(&left)
		if err != nil {
			t.Fatalf("count children: %v", err)
		}
		if left != 0 {
			t.Errorf("%d child rows survived the delete", left)
		}
	})
}

func TestExecutionEventsKeepInsertionOrder(t *testing.T) {
	pool := migratedTestDatabase(t)
	ctx := context.Background()
	fixtures := []string{
		`INSERT INTO users (id, email, password_hash) VALUES ('` + userID + `', 'ana@example.com', 'x')`,
		`INSERT INTO workspaces (id, name) VALUES ('` + workspaceID + `', 'Acme')`,
		`INSERT INTO workflows (id, workspace_id, name, status, created_by) VALUES ('` + workflowA + `', '` + workspaceID + `', 'A', 'DRAFT', '` + userID + `')`,
		`INSERT INTO workflow_versions (id, workflow_id, version_number, schema_version, definition, created_by) VALUES ('` + versionA1 + `', '` + workflowA + `', 1, '1.0', ` + definitionJSON + `, '` + userID + `')`,
		insertExecution("QUEUED", `, id`, `, '`+executionA+`'`),
	}
	for _, stmt := range fixtures {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("fixture failed: %v\n%s", err, stmt)
		}
	}

	// Una sola transacción: now() es el mismo para todos los eventos, así que
	// el orden tiene que venir de sequence.
	want := []string{"execution.queued", "node.queued", "execution.started", "node.started", "node.succeeded"}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range want {
		if _, err := tx.Exec(ctx, `INSERT INTO execution_events (execution_id, event_type) VALUES ($1, $2)`, executionA, typ); err != nil {
			t.Fatalf("insert %s: %v", typ, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(ctx, `SELECT event_type FROM execution_events WHERE execution_id = $1 ORDER BY sequence`, executionA)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			t.Fatal(err)
		}
		got = append(got, typ)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
