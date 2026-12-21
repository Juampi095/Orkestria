-- Motor de ejecución (spec §2.6-2.9, §5, §6.1; ADR-002, ADR-005, ADR-006).
-- Como en 00002, la base repite las invariantes de integridad del dominio
-- (estados válidos, timestamps coherentes con el estado, pertenencia al mismo
-- workspace y workflow) como defensa en profundidad.
--
-- Dueño de las filas: una ejecución es dueña de sus nodos, jobs y eventos
-- (ON DELETE CASCADE, decisión D5 de M2) para que la limpieza por retención
-- borre una ejecución entera con un solo DELETE. Hacia workflows y versiones
-- se mantiene RESTRICT: el historial nunca deja referencias colgadas.

-- +goose Up

-- Destinos de las FKs compuestas: aseguran que una ejecución o un webhook
-- pertenecen al mismo workspace que su workflow.
ALTER TABLE workflows ADD CONSTRAINT workflows_workspace_id_id_key UNIQUE (workspace_id, id);

-- Un webhook por workflow (decisión D7): crear o rotar actualiza esta fila.
-- No hay trigger_node_id (desvío de §6.1, ADR-014): el MVP tiene un solo
-- trigger por versión y se toma el de la versión publicada al recibir el request.
CREATE TABLE workflow_webhook_endpoints (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    workflow_id  uuid NOT NULL,
    -- Identificador público de la URL: 16 bytes aleatorios en base64url.
    public_id    text NOT NULL CHECK (public_id ~ '^[A-Za-z0-9_-]{22}$'),
    -- SHA-256 del secreto; el secreto en claro se muestra una sola vez.
    secret_hash  bytea NOT NULL CHECK (octet_length(secret_hash) = 32),
    enabled      boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT workflow_webhook_endpoints_public_id_key UNIQUE (public_id),
    CONSTRAINT workflow_webhook_endpoints_workflow_id_key UNIQUE (workflow_id),
    -- Destino de la FK compuesta de workflow_executions: el webhook de una
    -- ejecución tiene que ser del mismo workflow.
    CONSTRAINT workflow_webhook_endpoints_workflow_id_id_key UNIQUE (workflow_id, id),
    CONSTRAINT workflow_webhook_endpoints_workflow_fkey
        FOREIGN KEY (workspace_id, workflow_id) REFERENCES workflows (workspace_id, id) ON DELETE RESTRICT
);

CREATE TABLE workflow_executions (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        uuid NOT NULL,
    workflow_id         uuid NOT NULL,
    workflow_version_id uuid NOT NULL,
    webhook_endpoint_id uuid,
    trigger_type        text NOT NULL CHECK (trigger_type IN ('manual', 'webhook')),
    status              text NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'CANCEL_REQUESTED', 'SUCCEEDED', 'FAILED', 'CANCELLED')),
    trigger_payload     jsonb NOT NULL,
    final_output        jsonb,
    idempotency_key     text CHECK (char_length(idempotency_key) BETWEEN 1 AND 255),
    created_at          timestamptz NOT NULL DEFAULT now(),
    started_at          timestamptz,
    finished_at         timestamptz,
    cancel_requested_at timestamptz,
    CONSTRAINT workflow_executions_workflow_fkey
        FOREIGN KEY (workspace_id, workflow_id) REFERENCES workflows (workspace_id, id) ON DELETE RESTRICT,
    -- La versión ejecutada tiene que ser del mismo workflow (ADR-003).
    CONSTRAINT workflow_executions_version_fkey
        FOREIGN KEY (workflow_id, workflow_version_id) REFERENCES workflow_versions (workflow_id, id) ON DELETE RESTRICT,
    -- El webhook que la disparó tiene que ser del mismo workflow. Con
    -- webhook_endpoint_id NULL (ejecución manual) la FK no se verifica.
    CONSTRAINT workflow_executions_webhook_fkey
        FOREIGN KEY (workflow_id, webhook_endpoint_id) REFERENCES workflow_webhook_endpoints (workflow_id, id) ON DELETE RESTRICT,
    CONSTRAINT workflow_executions_webhook_matches_trigger CHECK ((trigger_type = 'webhook') = (webhook_endpoint_id IS NOT NULL)),
    -- Idempotency-Key solo existe para webhooks (spec §4.3).
    CONSTRAINT workflow_executions_idempotency_needs_webhook CHECK (idempotency_key IS NULL OR webhook_endpoint_id IS NOT NULL),
    CONSTRAINT workflow_executions_finished_iff_terminal CHECK (
        (status IN ('SUCCEEDED', 'FAILED', 'CANCELLED')) = (finished_at IS NOT NULL)
    ),
    -- CANCELLED puede no haber arrancado nunca (cancelada en QUEUED).
    CONSTRAINT workflow_executions_started CHECK (
        status IN ('QUEUED', 'CANCELLED') OR started_at IS NOT NULL
    ),
    CONSTRAINT workflow_executions_cancel_requested CHECK (
        status <> 'CANCEL_REQUESTED' OR cancel_requested_at IS NOT NULL
    ),
    CONSTRAINT workflow_executions_output_only_on_success CHECK (
        final_output IS NULL OR status = 'SUCCEEDED'
    )
);

-- Listado paginado por keyset (decisión D9), igual que workflows en 00003.
CREATE INDEX workflow_executions_workspace_recent_idx ON workflow_executions (workspace_id, created_at DESC, id DESC);
CREATE INDEX workflow_executions_workflow_recent_idx ON workflow_executions (workflow_id, created_at DESC, id DESC);
-- Deduplicación de webhooks (spec §6.2): la misma clave en el mismo endpoint
-- devuelve la ejecución original.
CREATE UNIQUE INDEX workflow_executions_webhook_idempotency_key
    ON workflow_executions (webhook_endpoint_id, idempotency_key)
    WHERE webhook_endpoint_id IS NOT NULL AND idempotency_key IS NOT NULL;

CREATE TABLE node_executions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    execution_id  uuid NOT NULL REFERENCES workflow_executions (id) ON DELETE CASCADE,
    -- Orden en que se alcanzaron los nodos. Igual que en execution_events, no
    -- depende del reloj: dos nodos pueden compartir created_at y un uuid
    -- aleatorio no ordena.
    sequence      bigint GENERATED ALWAYS AS IDENTITY,
    node_id       text NOT NULL,
    node_type     text NOT NULL,
    status        text NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'RETRY_WAIT', 'SUCCEEDED', 'FAILED', 'CANCELLED')),
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    input_data    jsonb NOT NULL,
    output_data   jsonb,
    error_data    jsonb,
    created_at    timestamptz NOT NULL DEFAULT now(),
    started_at    timestamptz,
    finished_at   timestamptz,
    -- Sin loops en el MVP: cada nodo se ejecuta como mucho una vez (spec §2.7).
    -- También sirve de índice para buscar los nodos de una ejecución.
    CONSTRAINT node_executions_execution_node_key UNIQUE (execution_id, node_id),
    CONSTRAINT node_executions_sequence_key UNIQUE (sequence),
    -- Destino de la FK compuesta de execution_events.
    CONSTRAINT node_executions_execution_id_id_key UNIQUE (execution_id, id),
    CONSTRAINT node_executions_finished_iff_terminal CHECK (
        (status IN ('SUCCEEDED', 'FAILED', 'CANCELLED')) = (finished_at IS NOT NULL)
    ),
    CONSTRAINT node_executions_output_iff_succeeded CHECK ((status = 'SUCCEEDED') = (output_data IS NOT NULL)),
    CONSTRAINT node_executions_failed_has_error CHECK (status <> 'FAILED' OR error_data IS NOT NULL)
);

CREATE INDEX node_executions_execution_sequence_idx ON node_executions (execution_id, sequence);

-- Cola durable (ADR-002). Un job por nodo: los reintentos reusan la fila.
CREATE TABLE execution_jobs (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_execution_id uuid NOT NULL REFERENCES node_executions (id) ON DELETE CASCADE,
    status            text NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'COMPLETED', 'DEAD')),
    available_at      timestamptz NOT NULL DEFAULT now(),
    locked_by         text,
    locked_until      timestamptz,
    -- También es el token de fencing: el worker solo puede cerrar el job si
    -- attempt_count sigue siendo el que vio al tomarlo (decisión D2).
    attempt_count     integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    last_error        jsonb,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT execution_jobs_node_execution_id_key UNIQUE (node_execution_id),
    -- El lease existe solo mientras el job está tomado.
    CONSTRAINT execution_jobs_lease_iff_running CHECK (
        (status = 'RUNNING') = (locked_by IS NOT NULL) AND (status = 'RUNNING') = (locked_until IS NOT NULL)
    )
);

-- Índices parciales: el worker solo busca jobs QUEUED disponibles y el
-- reaper solo leases RUNNING vencidos. Los jobs terminados, que son la gran
-- mayoría con el tiempo, no ocupan estos índices (spec §6.2 pide
-- (status, available_at) y (status, locked_until); esto es lo mismo, más chico).
CREATE INDEX execution_jobs_queued_idx ON execution_jobs (available_at) WHERE status = 'QUEUED';
CREATE INDEX execution_jobs_lease_idx ON execution_jobs (locked_until) WHERE status = 'RUNNING';

-- Historial append-only (spec §2.9).
CREATE TABLE execution_events (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    execution_id      uuid NOT NULL REFERENCES workflow_executions (id) ON DELETE CASCADE,
    node_execution_id uuid,
    -- Orden total del timeline: varios eventos de una misma transacción
    -- comparten occurred_at, y un uuid aleatorio no ordena.
    sequence          bigint GENERATED ALWAYS AS IDENTITY,
    event_type        text NOT NULL CHECK (event_type ~ '^[a-z_]+\.[a-z_]+$'),
    payload           jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(payload) = 'object'),
    occurred_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT execution_events_sequence_key UNIQUE (sequence),
    -- El nodo del evento tiene que ser de la misma ejecución. Con
    -- node_execution_id NULL (evento de la ejecución) la FK no se evalúa.
    CONSTRAINT execution_events_node_execution_fkey
        FOREIGN KEY (execution_id, node_execution_id) REFERENCES node_executions (execution_id, id) ON DELETE CASCADE
);

CREATE INDEX execution_events_execution_sequence_idx ON execution_events (execution_id, sequence);

-- +goose Down
DROP TABLE execution_events;
DROP TABLE execution_jobs;
DROP TABLE node_executions;
DROP TABLE workflow_executions;
DROP TABLE workflow_webhook_endpoints;
ALTER TABLE workflows DROP CONSTRAINT workflows_workspace_id_id_key;
