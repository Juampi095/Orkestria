-- Workflows y versiones inmutables (spec §2.2, §2.3, §6.1; ADR-003, ADR-012).
-- La base repite las invariantes de integridad del dominio (estados válidos,
-- versión publicada del mismo workflow) como defensa en profundidad. Las
-- reglas de entrada que pueden cambiar (largos de nombre, etc.) viven solo en
-- el dominio.

-- +goose Up
CREATE TABLE workflows (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id         uuid NOT NULL REFERENCES workspaces (id) ON DELETE RESTRICT,
    name                 text NOT NULL CHECK (btrim(name) <> ''),
    description          text NOT NULL DEFAULT '',
    status               text NOT NULL CHECK (status IN ('DRAFT', 'ACTIVE', 'PAUSED', 'ARCHIVED')),
    published_version_id uuid,
    created_by           uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    -- DRAFT nunca tiene versión publicada; ACTIVE y PAUSED siempre; ARCHIVED
    -- puede venir de cualquiera de los anteriores.
    CONSTRAINT workflows_published_matches_status CHECK (
        CASE status
            WHEN 'DRAFT' THEN published_version_id IS NULL
            WHEN 'ARCHIVED' THEN true
            ELSE published_version_id IS NOT NULL
        END
    )
);

CREATE INDEX workflows_workspace_id_idx ON workflows (workspace_id);

CREATE TABLE workflow_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id    uuid NOT NULL REFERENCES workflows (id) ON DELETE RESTRICT,
    version_number integer NOT NULL CHECK (version_number > 0),
    schema_version text NOT NULL,
    definition     jsonb NOT NULL,
    created_by     uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at     timestamptz NOT NULL DEFAULT now(),
    published_at   timestamptz,
    -- También sirve de índice para listar las versiones de un workflow.
    CONSTRAINT workflow_versions_number_key UNIQUE (workflow_id, version_number),
    -- Destino de la FK compuesta de workflows.published_version_id.
    CONSTRAINT workflow_versions_workflow_id_id_key UNIQUE (workflow_id, id),
    CONSTRAINT workflow_versions_definition_object CHECK (jsonb_typeof(definition) = 'object'),
    CONSTRAINT workflow_versions_schema_version_matches CHECK (schema_version = definition ->> 'schema_version')
);

-- FK compuesta: la versión publicada tiene que pertenecer al mismo workflow.
-- Se agrega después porque las dos tablas se referencian entre sí. Con
-- published_version_id NULL la FK no se evalúa (MATCH SIMPLE).
ALTER TABLE workflows
    ADD CONSTRAINT workflows_published_version_fkey
    FOREIGN KEY (id, published_version_id) REFERENCES workflow_versions (workflow_id, id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE workflows DROP CONSTRAINT workflows_published_version_fkey;
DROP TABLE workflow_versions;
DROP TABLE workflows;
